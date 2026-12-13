package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"cortex/internal/actions"
	"cortex/internal/llm"
	"cortex/internal/store"
	"cortex/internal/tools"
)

// The loop never performs a write. A write tool returns a proposal; this file
// records it and pauses the run. The orchestrator only holds a *tools.Registry
// (proposals), never a tools.Writer, so no prompt injection can reach an upstream
// mutation.

// RunStatusAwaitingApproval is the agent_runs status of a run paused for a human.
// Exported for the event stream and chat UI, which treat a paused run specially.
const RunStatusAwaitingApproval = "awaiting_approval"

type proposalOutcome struct {
	actionID uuid.UUID
	// waiting: a fresh pending row was created, so the run must pause.
	waiting bool
	// refused explains why no row was created (rate limit); it becomes the
	// observation.
	refused string
	// settled describes the decision an identical proposal already received
	// (retried run, or re-proposal after resume). Pausing again would wait forever.
	settled string
}

// recordProposal persists a proposed write and reports what the loop should do.
// The row and its action_proposed event share one transaction.
func (o *Orchestrator) recordProposal(
	ctx context.Context,
	state *runState,
	iteration int,
	call llm.ToolCall,
	proposal *tools.Proposal,
) (proposalOutcome, error) {
	key, err := actions.IdempotencyKey(state.runID, proposal.Action, proposal.Payload)
	if err != nil {
		return proposalOutcome{}, err
	}

	var out proposalOutcome
	err = o.withTx(ctx, func(q store.Querier) error {
		if refusal, err := o.checkWriteLimit(ctx, q, state); err != nil {
			return err
		} else if refusal != "" {
			out.refused = refusal
			return nil
		}

		row, err := q.InsertAgentAction(ctx, store.InsertAgentActionParams{
			AgentRunID:      state.runID,
			UserID:          state.ownerID,
			Source:          proposal.Source,
			Action:          proposal.Action,
			ProposedPayload: proposal.Payload,
			IdempotencyKey:  key,
		})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			// Key collision: this exact write was already proposed for this run.
			existing, getErr := q.GetAgentActionByIdempotencyKey(ctx, key)
			if getErr != nil {
				return fmt.Errorf("load existing action for %s: %w", proposal.Action, getErr)
			}
			out.actionID = existing.ID
			if existing.Status == actions.StatusPending {
				// Still undecided, e.g. a crashed run retried before anyone decided.
				out.waiting = true
				return nil
			}
			out.settled = settledNote(existing)
			return nil
		case err != nil:
			return fmt.Errorf("record proposed action %s: %w", proposal.Action, err)
		}

		out.actionID = row.ID
		out.waiting = true
		return appendEvent(ctx, q, state.runID, EventActionProposed, actionProposedPayload{
			Iteration:  iteration,
			ActionID:   row.ID,
			ToolCallID: call.ID,
			Tool:       call.Name,
			Source:     proposal.Source,
			Action:     proposal.Action,
			Summary:    proposal.Summary,
			Payload:    proposal.Payload,
		})
	})
	if err != nil {
		return proposalOutcome{}, err
	}
	return out, nil
}

// checkWriteLimit returns refusal text when the owner hit their hourly write
// ceiling, else "". Checked at proposal time so the model can explain it,
// rather than after a human has spent attention approving.
func (o *Orchestrator) checkWriteLimit(ctx context.Context, q store.Querier, state *runState) (string, error) {
	if o.writesPerUserPerHour <= 0 {
		return "", nil
	}
	since := o.now().Add(-time.Hour).UTC()
	count, err := q.CountExecutedActionsSince(ctx, store.CountExecutedActionsSinceParams{
		UserID: state.ownerID,
		Since:  pgtype.Timestamptz{Time: since, Valid: true},
	})
	if err != nil {
		return "", fmt.Errorf("count recent writes: %w", err)
	}
	if count < int64(o.writesPerUserPerHour) {
		return "", nil
	}
	return fmt.Sprintf("This account has already performed %d writes in the last hour, which is the "+
		"limit (%d), so no further write can be proposed right now. Nothing was recorded. Answer the "+
		"question with what you have, and say plainly that the write could not be proposed because "+
		"the hourly limit was reached.", count, o.writesPerUserPerHour), nil
}

// settledNote describes a decision an identical earlier proposal received.
func settledNote(row store.AgentAction) string {
	var b strings.Builder
	b.WriteString("ALREADY DECIDED: this exact request was proposed earlier in this run and is no " +
		"longer waiting.\n")
	switch row.Status {
	case actions.StatusExecuted:
		fmt.Fprintf(&b, "It was approved and carried out. %s\n", resultSentence(row.Result))
		b.WriteString("It has therefore already happened once. Do not propose it again.")
	case actions.StatusRejected:
		reason := "no reason was given"
		if row.RejectReason != nil && strings.TrimSpace(*row.RejectReason) != "" {
			reason = strings.TrimSpace(*row.RejectReason)
		}
		fmt.Fprintf(&b, "A person rejected it, with this reason: %s\n", reason)
		b.WriteString("Do not propose it again. Either answer without it, or propose something " +
			"materially different that addresses the reason.")
	case actions.StatusFailed:
		detail := "no error was recorded"
		if row.Error != nil && strings.TrimSpace(*row.Error) != "" {
			detail = strings.TrimSpace(*row.Error)
		}
		fmt.Fprintf(&b, "It was approved but failed: %s\n", detail)
		b.WriteString("Do not retry it automatically — say in your answer that it was attempted " +
			"and failed, and what the error was.")
	case actions.StatusExpired:
		b.WriteString("Nobody decided in time, so it expired and can no longer be carried out.\n")
		b.WriteString("Answer without it and say that it was never approved.")
	default:
		fmt.Fprintf(&b, "Its status is %q.\n", row.Status)
		b.WriteString("Do not propose it again.")
	}
	return b.String()
}

// resultSentence renders an executed action's result for the model, tolerating a
// missing or non-object result.
func resultSentence(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	var detail map[string]any
	if err := json.Unmarshal(raw, &detail); err != nil {
		return ""
	}
	if summary, ok := detail["summary"].(string); ok && strings.TrimSpace(summary) != "" {
		// Quotes the payload's subject line, which is third-party text.
		return untrustedInline(summary)
	}
	parts := make([]string, 0, 3)
	for _, key := range []string{"issue_key", "message_id", "page_id"} {
		if value, ok := detail[key].(string); ok && value != "" {
			parts = append(parts, key+" "+value)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return "The result was: " + strings.Join(parts, ", ") + "."
}

// pause records the pause and returns nil so River treats the job as done: no
// worker is held while waiting. A later decision enqueues a fresh job that
// rebuilds the loop from the event log.
func (o *Orchestrator) pause(ctx context.Context, state *runState) error {
	inputTokens := int32(state.inputTokens)
	outputTokens := int32(state.outputTokens)

	// Detached so a shutting-down worker still records the pause instead of
	// leaving the run 'running' with nobody driving it.
	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), persistTimeout)
	defer cancel()

	waiting := state.pending
	err := o.withTx(persistCtx, func(q store.Querier) error {
		if err := appendEvent(persistCtx, q, state.runID, EventRunPaused, runPausedPayload{
			Iteration:      state.iterations,
			Waiting:        waiting,
			IterationsUsed: state.iterations,
			InputTokens:    state.inputTokens,
			OutputTokens:   state.outputTokens,
		}); err != nil {
			return err
		}
		if _, err := q.PauseAgentRun(persistCtx, store.PauseAgentRunParams{
			ID:           state.runID,
			InputTokens:  &inputTokens,
			OutputTokens: &outputTokens,
		}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				// The run already left 'running' (e.g. a concurrent failure). The
				// proposals will expire on their own.
				o.logger.Warn("agent: run was not running when pausing", "run_id", state.runID)
				return nil
			}
			return fmt.Errorf("pause agent run: %w", err)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("pause run %s: %w", state.runID, err)
	}
	o.logger.Info("agent: run paused for approval",
		"run_id", state.runID, "iteration", state.iterations, "actions", len(waiting))
	return nil
}

// finishProposal turns a write tool's result into an observation and, for a fresh
// proposal, marks the run as waiting. It bypasses fitToContext (summarizing this
// instruction could change the model's next move) and the result cache (the answer
// changes once a human decides).
func (o *Orchestrator) finishProposal(
	ctx context.Context,
	state *runState,
	iteration int,
	call llm.ToolCall,
	result tools.Result,
	finish func(observation, status, errText string, opts toolOutcome) (string, error),
) (string, error) {
	proposal := result.Proposal

	out, err := o.recordProposal(ctx, state, iteration, call, proposal)
	if err != nil {
		return "", err
	}

	switch {
	case out.refused != "":
		// No row created: error status in the trace, but an observation the model
		// can act on rather than a run-ending failure.
		return finish(fenceSystem(call.Name, out.refused), "error", "write limit reached", toolOutcome{
			rawLength: len(out.refused),
		})

	case out.settled != "":
		return finish(fenceSystem(call.Name, out.settled), "ok", "", toolOutcome{
			rawLength: len(out.settled),
		})

	case out.waiting:
		state.pending = append(state.pending, pausedAction{
			ActionID: out.actionID,
			Source:   proposal.Source,
			Action:   proposal.Action,
			Summary:  proposal.Summary,
		})
		observation := fenceSystem(call.Name, result.Content)
		return finish(observation, "ok", "", toolOutcome{rawLength: len(result.Content)})

	default:
		// Unreachable unless a new outcome is added; fail rather than pause on a
		// proposal that may not exist.
		return "", fmt.Errorf("agent: recording the %s proposal produced no outcome", call.Name)
	}
}
