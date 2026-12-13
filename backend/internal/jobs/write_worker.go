package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"cortex/internal/actions"
	"cortex/internal/agent"
	"cortex/internal/store"
	"cortex/internal/tools"
)

// ExecuteWriteWorker performs one approved write. It is the only code that
// causes upstream side effects. Exactly-once: the row moves 'approved' to
// 'executing' (CAS) before the upstream call, so a River retry sends nothing.
type ExecuteWriteWorker struct {
	river.WorkerDefaults[ExecuteWriteArgs]

	db store.Beginner
	// writersForUser builds the executors from the user's own connections, so the
	// write goes out with their credentials.
	writersForUser func(ctx context.Context, userID uuid.UUID) (*actions.Registry, error)
	queue          *Queue
	logger         *slog.Logger
}

// NewExecuteWriteWorker builds the worker.
func NewExecuteWriteWorker(
	db store.Beginner,
	writersForUser func(ctx context.Context, userID uuid.UUID) (*actions.Registry, error),
	queue *Queue,
	logger *slog.Logger,
) (*ExecuteWriteWorker, error) {
	if db == nil {
		return nil, errors.New("jobs: db is required")
	}
	if writersForUser == nil {
		return nil, errors.New("jobs: writersForUser is required")
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &ExecuteWriteWorker{db: db, writersForUser: writersForUser, queue: queue, logger: logger}, nil
}

// Work performs the job's action. It errors only when the outcome could not be
// recorded; upstream failures are saved as 'failed', never retried.
func (w *ExecuteWriteWorker) Work(ctx context.Context, job *river.Job[ExecuteWriteArgs]) error {
	actionID := job.Args.ActionID
	w.logger.Info("write execution job started",
		"action_id", actionID, "job_id", job.ID, "attempt", job.Attempt)

	// Resolve owner and writers before claiming: a transient credential failure
	// then leaves the row 'approved' for a clean retry, instead of 'executing',
	// which a retry would treat as an interrupted send.
	owner, err := w.actionOwner(ctx, actionID)
	if err != nil {
		return err
	}
	if owner == nil {
		// Gone, already done, or never approved.
		return nil
	}

	registry, err := w.writersForUser(ctx, *owner)
	if err != nil {
		// Nothing claimed yet; the retry starts over.
		return fmt.Errorf("build writers for user %s: %w", *owner, err)
	}

	claimed, err := w.claim(ctx, actionID, job.Attempt)
	if err != nil {
		return err
	}
	if claimed == nil {
		return nil
	}

	writer, found := registry.Get(claimed.Action)
	if !found {
		return w.settle(ctx, claimed, nil, fmt.Errorf(
			"this account can no longer perform %q — the connection it needs was removed or its "+
				"writes were switched off after the approval", claimed.Action))
	}

	payload := claimed.FinalPayload
	if len(payload) == 0 {
		// Approval stores the final payload; fall back to the proposal.
		payload = claimed.ProposedPayload
	}

	outcome, execErr := writer.Execute(ctx, payload)
	if execErr != nil {
		w.logger.Error("write execution failed",
			"action_id", actionID, "action", claimed.Action, "error", execErr)
		// A writer may describe a failure too; keep that alongside the error.
		if outcome.Detail == nil {
			return w.settle(ctx, claimed, nil, execErr)
		}
		return w.settle(ctx, claimed, &outcome, execErr)
	}

	w.logger.Info("write executed", "action_id", actionID, "action", claimed.Action)
	return w.settle(ctx, claimed, &outcome, nil)
}

// actionOwner reads the action's owner without claiming the row, so writers
// can be built first. Nil means nothing worth claiming.
func (w *ExecuteWriteWorker) actionOwner(ctx context.Context, actionID uuid.UUID) (*uuid.UUID, error) {
	var owner *uuid.UUID
	err := w.inTx(ctx, func(_ pgx.Tx, q store.Querier) error {
		row, err := q.GetAgentAction(ctx, actionID)
		if errors.Is(err, pgx.ErrNoRows) {
			w.logger.Warn("write execution job for an action that no longer exists",
				"action_id", actionID)
			return nil
		}
		if err != nil {
			return fmt.Errorf("load action %s: %w", actionID, err)
		}
		// Cheap pre-filter; claim is the real guard. 'executing' still needs claim's
		// interrupted-attempt handling.
		if row.Status != actions.StatusApproved && row.Status != actions.StatusExecuting {
			w.logger.Info("write execution job skipped, action is not awaiting execution",
				"action_id", actionID, "status", row.Status)
			return nil
		}
		id := row.UserID
		owner = &id
		return nil
	})
	if err != nil {
		return nil, err
	}
	return owner, nil
}

// claim moves the action from 'approved' to 'executing' and returns it, or nil
// when there is nothing to perform.
func (w *ExecuteWriteWorker) claim(ctx context.Context, actionID uuid.UUID, attempt int) (*store.AgentAction, error) {
	var claimed *store.AgentAction

	err := w.inTx(ctx, func(tx pgx.Tx, q store.Querier) error {
		row, err := q.BeginExecutingAgentAction(ctx, actionID)
		if err == nil {
			claimed = &row
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("claim action %s: %w", actionID, err)
		}

		// Not 'approved': check which state, since one needs handling.
		existing, err := q.GetAgentAction(ctx, actionID)
		if errors.Is(err, pgx.ErrNoRows) {
			w.logger.Warn("write execution job for an action that no longer exists", "action_id", actionID)
			return nil
		}
		if err != nil {
			return fmt.Errorf("load action %s: %w", actionID, err)
		}

		if existing.Status == actions.StatusExecuting && attempt > 1 {
			// A previous attempt claimed the row and died. Whether it reached upstream is
			// unknown, so never re-send: mark failed and say so.
			w.logger.Error("write execution was interrupted mid-attempt; not retrying the send",
				"action_id", actionID, "action", existing.Action, "attempt", attempt)
			return w.recordInterrupted(ctx, tx, q, existing)
		}

		w.logger.Info("write execution job skipped, action is not awaiting execution",
			"action_id", actionID, "status", existing.Status)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return claimed, nil
}

// recordInterrupted marks a half-performed write failed and unblocks its run.
func (w *ExecuteWriteWorker) recordInterrupted(
	ctx context.Context,
	tx pgx.Tx,
	q store.Querier,
	row store.AgentAction,
) error {
	const message = "interrupted while being carried out, so whether it took effect is unknown; " +
		"it was not retried, because retrying a write that may already have landed is worse than " +
		"reporting the uncertainty"

	failed, err := q.FailInterruptedAgentAction(ctx, store.FailInterruptedAgentActionParams{
		ID:    row.ID,
		Error: strPtr(message),
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // somebody else settled it first
		}
		return fmt.Errorf("record interrupted action %s: %w", row.ID, err)
	}
	if err := agent.RecordActionFailed(ctx, q, failed.AgentRunID, failed.ID, failed.Action, message); err != nil {
		return err
	}
	return w.resumeIfSettled(ctx, tx, q, failed.AgentRunID)
}

// settle records the outcome of an attempted write and unblocks its run, in one
// transaction for the row, the event and the resume decision.
func (w *ExecuteWriteWorker) settle(
	ctx context.Context,
	row *store.AgentAction,
	outcome *tools.WriteOutcome,
	execErr error,
) error {
	// Detached from the job context: a send that happened must be recorded even
	// during shutdown, or someone may send it again.
	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), settleTimeout)
	defer cancel()

	return w.inTx(persistCtx, func(tx pgx.Tx, q store.Querier) error {
		if execErr != nil {
			message := execErr.Error()
			var detail []byte
			if outcome != nil {
				encoded, err := json.Marshal(resultRecord{Summary: outcome.Summary, Detail: outcome.Detail})
				if err != nil {
					return fmt.Errorf("encode action result: %w", err)
				}
				detail = encoded
			}
			failed, err := q.FailAgentAction(persistCtx, store.FailAgentActionParams{
				ID:     row.ID,
				Error:  strPtr(message),
				Result: detail,
			})
			if err != nil {
				if errors.Is(err, pgx.ErrNoRows) {
					return nil
				}
				return fmt.Errorf("record failed action %s: %w", row.ID, err)
			}
			if err := agent.RecordActionFailed(persistCtx, q, failed.AgentRunID, failed.ID,
				failed.Action, message); err != nil {
				return err
			}
			return w.resumeIfSettled(persistCtx, tx, q, failed.AgentRunID)
		}

		detail, err := json.Marshal(resultRecord{Summary: outcome.Summary, Detail: outcome.Detail})
		if err != nil {
			return fmt.Errorf("encode action result: %w", err)
		}
		done, err := q.FinishAgentAction(persistCtx, store.FinishAgentActionParams{
			ID:     row.ID,
			Result: detail,
		})
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			return fmt.Errorf("record executed action %s: %w", row.ID, err)
		}
		if err := agent.RecordActionExecuted(persistCtx, q, done.AgentRunID, done.ID, done.Action,
			outcome.Summary, outcome.Detail); err != nil {
			return err
		}
		return w.resumeIfSettled(persistCtx, tx, q, done.AgentRunID)
	})
}

// resumeIfSettled enqueues a resume once nothing on the run is outstanding, so
// at most one resume is queued per pause.
func (w *ExecuteWriteWorker) resumeIfSettled(
	ctx context.Context,
	tx pgx.Tx,
	q store.Querier,
	runID uuid.UUID,
) error {
	if w.queue == nil {
		// Wiring mistake only (jobs.New injects the queue); the symptom is a run that
		// never answers.
		w.logger.Error("cannot enqueue a resume: the worker has no queue",
			"run_id", runID)
		return nil
	}
	// Serialize per run, or two concurrent settlements each see the other as
	// outstanding and neither resumes.
	if _, err := q.LockAgentRunForSettlement(ctx, runID); err != nil {
		return fmt.Errorf("lock run %s for settlement: %w", runID, err)
	}
	// Counted in this transaction so the row just settled is included.
	unsettled, err := q.CountUnsettledActionsByRun(ctx, runID)
	if err != nil {
		return fmt.Errorf("count unsettled actions for run %s: %w", runID, err)
	}
	if unsettled > 0 {
		return nil
	}
	// Same transaction, so the job can't start before the settlement is visible.
	if err := w.queue.EnqueueResumeRun(ctx, tx, runID); err != nil {
		return fmt.Errorf("enqueue resume of run %s: %w", runID, err)
	}
	return nil
}

// inTx runs fn in a transaction, passing both the pgx.Tx (for River's InsertTx)
// and the scoped queries. Rollback uses an uncancellable context: pgx drops the
// connection if it can't send ROLLBACK.
func (w *ExecuteWriteWorker) inTx(ctx context.Context, fn func(tx pgx.Tx, q store.Querier) error) error {
	tx, err := w.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer tx.Rollback(context.WithoutCancel(ctx)) //nolint:errcheck // no-op once committed

	if err := fn(tx, store.New(tx)); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit transaction: %w", err)
	}
	return nil
}

// resultRecord is the shape stored in agent_actions.result. Summary is shared
// by the audit view and the agent's resume message.
type resultRecord struct {
	Summary string         `json:"summary"`
	Detail  map[string]any `json:"detail,omitempty"`
}

// settleTimeout bounds recording an outcome, on a context detached from the job.
const settleTimeout = 10 * time.Second

func strPtr(s string) *string { return &s }
