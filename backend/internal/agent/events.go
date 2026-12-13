package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"cortex/internal/llm"
	"cortex/internal/store"
)

// run_events is an append-only log with a gap-free seq per run. The trace panel
// streams it, and pause/resume rebuilds the model's transcript from it, so every
// event the model saw must carry enough to replay that turn exactly.
const (
	// EventRunStarted opens a run with the query, system prompt and history.
	EventRunStarted = "run_started"
	// EventLLMCall records one generation, including any tool calls requested.
	EventLLMCall = "llm_call"
	// EventToolCallStarted records a tool invocation with its full arguments.
	EventToolCallStarted = "tool_call_started"
	// EventToolCallFinished records the observation handed back to the model.
	EventToolCallFinished = "tool_call_finished"
	// EventContextCompaction records old observations rewritten into summaries.
	// It stores the full replacement text so replay is a verbatim substitution.
	EventContextCompaction = "context_compaction"
	// EventCitations records the citation pass: surviving markers and drop count.
	EventCitations = "citations"
	// EventAnswer records the final answer text.
	EventAnswer = "answer"
	// EventRunFinished closes a successful run.
	EventRunFinished = "run_finished"
	// EventRunFailed closes a failed run.
	EventRunFailed = "run_failed"

	// EventActionProposed records a proposed write with its full payload. Not
	// replayed: the model's view of it is the tool_call_finished observation.
	EventActionProposed = "action_proposed"
	// EventRunPaused records the loop waiting for a human. It closes the event
	// stream; the browser reopens it after posting a decision.
	EventRunPaused = "run_paused"
	// EventActionDecided records a human's approve or reject, with who and when.
	EventActionDecided = "action_decided"
	// EventActionExecuted records a write that landed and the upstream result.
	EventActionExecuted = "action_executed"
	// EventActionFailed records an approved write that failed.
	EventActionFailed = "action_failed"
	// EventRunResumed records the loop restarting after all proposals were decided.
	EventRunResumed = "run_resumed"
)

// LLM call purposes recorded on llm_calls.purpose and in llm_call events.
const (
	// PurposeAgentLoop is a normal reasoning turn inside the loop.
	PurposeAgentLoop = "agent_loop"
	// PurposeToolOutputSummary compresses an oversized tool result.
	PurposeToolOutputSummary = "tool_output_summary"
	// PurposeContextCompaction summarizes one old observation near the token budget.
	PurposeContextCompaction = "context_compaction_summary"
	// PurposeFinalAnswer is the forced answer after the iteration cap is hit.
	PurposeFinalAnswer = "final_answer"

	// PurposeResume is the first call after a pause for a human decision. It is
	// distinct from PurposeCompletenessCheck (both open with an injected turn) so
	// replayProgress does not think the completeness check already ran.
	PurposeResume = "resume"
	// PurposeCompletenessCheck re-reads the draft answer against the question once per run.
	PurposeCompletenessCheck = "completeness_check"

	// PurposeAnswerCitations attaches evidence markers to the accepted answer.
	PurposeAnswerCitations = "answer_citations"
)

// runStartedPayload is the payload of EventRunStarted.
type runStartedPayload struct {
	ConversationID uuid.UUID      `json:"conversation_id"`
	Query          string         `json:"query"`
	Model          string         `json:"model"`
	MaxIterations  int            `json:"max_iterations"`
	SystemPrompt   string         `json:"system_prompt"`
	Tools          []string       `json:"tools"`
	Sources        sourcesPayload `json:"sources"`
	History        []eventMessage `json:"history"`
}

// sourcesPayload records which workspace the run searched (demo or the owner's
// connected sources). Older events decode to the zero value, meaning "not recorded".
type sourcesPayload struct {
	Mode      string   `json:"mode"`
	Connected []string `json:"connected"`
	// Chosen marks a run whose question was limited to Connected.
	Chosen bool `json:"chosen,omitempty"`
}

// connectedOrEmpty keeps the recorded connected list a JSON array, never null.
func connectedOrEmpty(connected []string) []string {
	if connected == nil {
		return []string{}
	}
	return connected
}

// llmCallPayload is the payload of EventLLMCall.
type llmCallPayload struct {
	Purpose   string `json:"purpose"`
	Model     string `json:"model"`
	Iteration int    `json:"iteration"`
	// InjectedMessages are turns the loop itself added just before this call
	// (e.g. the forced-answer instruction). Required to rebuild the transcript.
	InjectedMessages []eventMessage  `json:"injected_messages,omitempty"`
	MessageCount     int             `json:"message_count"`
	Text             string          `json:"text"`
	ToolCalls        []eventToolCall `json:"tool_calls"`
	InputTokens      int             `json:"input_tokens"`
	OutputTokens     int             `json:"output_tokens"`
	LatencyMS        int64           `json:"latency_ms"`
}

// toolCallStartedPayload is the payload of EventToolCallStarted.
type toolCallStartedPayload struct {
	Iteration  int             `json:"iteration"`
	ToolCallID string          `json:"tool_call_id"`
	Tool       string          `json:"tool"`
	Arguments  json.RawMessage `json:"arguments"`
	// CanonicalArguments is the dedupe key.
	CanonicalArguments string `json:"canonical_arguments"`
}

// toolCallFinishedPayload is the payload of EventToolCallFinished.
// Observation is the exact post-truncation text the model saw.
type toolCallFinishedPayload struct {
	Iteration  int    `json:"iteration"`
	ToolCallID string `json:"tool_call_id"`
	Tool       string `json:"tool"`

	Observation string `json:"observation"`
	// RawContentLength is the pre-truncation size.
	RawContentLength int  `json:"raw_content_length"`
	Truncated        bool `json:"truncated"`
	Summarized       bool `json:"summarized"`

	EvidenceCount int             `json:"evidence_count"`
	Evidence      []eventEvidence `json:"evidence,omitempty"`
	Status        string          `json:"status"`
	Error         string          `json:"error,omitempty"`
	CacheHit      bool            `json:"cache_hit"`
	LatencyMS     int64           `json:"latency_ms"`
}

// contextCompactionPayload is the payload of EventContextCompaction.
type contextCompactionPayload struct {
	Iteration    int `json:"iteration"`
	TokensBefore int `json:"tokens_before"`
	TokensAfter  int `json:"tokens_after"`
	Budget       int `json:"budget"`
	// Compactions is oldest-first, the order the live loop applied them.
	Compactions []compactionEntry `json:"compactions"`
}

// compactionEntry is one observation rewritten by the context guard.
type compactionEntry struct {
	ToolCallID string `json:"tool_call_id"`
	// Content is the full replacement, byte-identical to the live transcript.
	Content string `json:"content"`
	// OriginalChars is the replaced observation's size (the original is in tool_call_finished).
	OriginalChars int `json:"original_chars"`
}

// citationsPayload is the payload of EventCitations.
// Skipped is explicit because "no evidence" and "citation call failed" both
// yield an empty Citations list.
type citationsPayload struct {
	Citations []eventCitation `json:"citations"`
	Dropped   int             `json:"dropped"`
	Evidence  int             `json:"evidence_count"`
	Skipped   string          `json:"skipped,omitempty"`
}

// eventCitation is one persisted citation as stored in an event payload.
type eventCitation struct {
	Marker      string    `json:"marker"`
	EvidenceID  uuid.UUID `json:"evidence_id"`
	EvidenceSeq int       `json:"evidence_seq"`
	Claim       string    `json:"claim"`
}

// answerPayload is the payload of EventAnswer.
type answerPayload struct {
	Answer     string `json:"answer"`
	Iterations int    `json:"iterations"`
	Forced     bool   `json:"forced"`
}

// runFinishedPayload is the payload of EventRunFinished.
type runFinishedPayload struct {
	Iterations   int   `json:"iterations"`
	ToolCalls    int   `json:"tool_calls"`
	InputTokens  int   `json:"input_tokens"`
	OutputTokens int   `json:"output_tokens"`
	LatencyMS    int64 `json:"latency_ms"`
}

// runFailedPayload is the payload of EventRunFailed.
type runFailedPayload struct {
	Error      string `json:"error"`
	Iterations int    `json:"iterations"`
	LatencyMS  int64  `json:"latency_ms"`
}

// actionProposedPayload is the payload of EventActionProposed.
// Payload is the proposal verbatim: the approval UI renders it, and it is the
// audit record of what the agent asked for, surviving later edits to the row.
type actionProposedPayload struct {
	Iteration  int             `json:"iteration"`
	ActionID   uuid.UUID       `json:"action_id"`
	ToolCallID string          `json:"tool_call_id"`
	Tool       string          `json:"tool"`
	Source     string          `json:"source"`
	Action     string          `json:"action"`
	Summary    string          `json:"summary"`
	Payload    json.RawMessage `json:"payload"`
}

// runPausedPayload is the payload of EventRunPaused.
type runPausedPayload struct {
	Iteration int `json:"iteration"`
	// Waiting lets a late-joining client render pending actions without a second request.
	Waiting []pausedAction `json:"waiting"`
	// Usage so far, so a paused run's cost is visible before it resumes.
	IterationsUsed int `json:"iterations_used"`
	InputTokens    int `json:"input_tokens"`
	OutputTokens   int `json:"output_tokens"`
}

// pausedAction identifies one action a paused run is waiting on.
type pausedAction struct {
	ActionID uuid.UUID `json:"action_id"`
	Source   string    `json:"source"`
	Action   string    `json:"action"`
	Summary  string    `json:"summary"`
}

// actionDecidedPayload is the payload of EventActionDecided.
type actionDecidedPayload struct {
	ActionID uuid.UUID `json:"action_id"`
	Action   string    `json:"action"`
	Status   string    `json:"status"`
	Reason   string    `json:"reason,omitempty"`
	// DecidedBy/DecidedAt duplicate the row so the trace renders from events
	// alone. Only the run's owner can decide, so the UI can show "you".
	DecidedBy *uuid.UUID `json:"decided_by,omitempty"`
	DecidedAt time.Time  `json:"decided_at"`
	// Edited reports whether the approved payload differs from the proposed one.
	Edited bool `json:"edited"`
}

// actionExecutedPayload is the payload of EventActionExecuted.
type actionExecutedPayload struct {
	ActionID uuid.UUID      `json:"action_id"`
	Action   string         `json:"action"`
	Summary  string         `json:"summary"`
	Result   map[string]any `json:"result,omitempty"`
}

// actionFailedPayload is the payload of EventActionFailed.
type actionFailedPayload struct {
	ActionID uuid.UUID `json:"action_id"`
	Action   string    `json:"action"`
	Error    string    `json:"error"`
}

// runResumedPayload is the payload of EventRunResumed.
// For the trace only; replay takes the decision text from the next llm_call's
// injected messages.
type runResumedPayload struct {
	Iteration int              `json:"iteration"`
	Decisions []resumeDecision `json:"decisions"`
}

// resumeDecision is one decided action as reported back into the loop.
type resumeDecision struct {
	ActionID uuid.UUID `json:"action_id"`
	Action   string    `json:"action"`
	Status   string    `json:"status"`
	Outcome  string    `json:"outcome"`
}

// eventMessage is a conversation turn as stored in an event payload.
type eventMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// eventToolCall is a model tool-call request as stored in an event payload.
// Arguments is always valid JSON so the payload marshals as jsonb even when the
// model emits malformed arguments; ArgumentsRaw keeps the literal text for replay.
type eventToolCall struct {
	ID           string          `json:"id"`
	Name         string          `json:"name"`
	Arguments    json.RawMessage `json:"arguments"`
	ArgumentsRaw string          `json:"arguments_raw,omitempty"`
}

// toEventToolCall converts a model tool call for storage, keeping the literal
// argument text when it is not valid JSON.
func toEventToolCall(tc llm.ToolCall) eventToolCall {
	out := eventToolCall{
		ID:        tc.ID,
		Name:      tc.Name,
		Arguments: normalizeArgs(tc.Arguments),
	}
	// Whitespace-only is invalid JSON but carries nothing; normalizeArgs gives {}.
	if strings.TrimSpace(string(tc.Arguments)) != "" && !json.Valid(tc.Arguments) {
		out.ArgumentsRaw = string(tc.Arguments)
	}
	return out
}

// arguments returns the argument text to replay, preferring the literal form the
// model produced.
func (c eventToolCall) arguments() json.RawMessage {
	if c.ArgumentsRaw != "" {
		return json.RawMessage(c.ArgumentsRaw)
	}
	return c.Arguments
}

// eventEvidence is an evidence item as stored in an event payload.
// Deliberately duplicated from the evidence table so a run replays from
// run_events alone.
type eventEvidence struct {
	Source     string `json:"source"`
	ExternalID string `json:"external_id"`
	Title      string `json:"title"`
	URL        string `json:"url"`
	Snippet    string `json:"snippet"`
	Timestamp  string `json:"timestamp,omitempty"`
}

// appendEvent writes the next run_events row. seq is computed in the INSERT so
// resumed runs continue it. max(seq)+1 is not atomic at READ COMMITTED; the run
// lock plus the unique (agent_run_id, seq) constraint make a race fail loudly.
func appendEvent(ctx context.Context, q store.Querier, runID uuid.UUID, eventType string, payload any) error {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal %s payload: %w", eventType, err)
	}
	// Separate statement so the insert's snapshot is taken after the lock
	// is held, and sees the previous appender's committed row.
	if err := q.LockRunEvents(ctx, runID); err != nil {
		return fmt.Errorf("lock %s events: %w", eventType, err)
	}
	if _, err := q.InsertRunEvent(ctx, store.InsertRunEventParams{
		AgentRunID: runID,
		Type:       eventType,
		Payload:    encoded,
	}); err != nil {
		return fmt.Errorf("insert %s event: %w", eventType, err)
	}
	return nil
}

// ReconstructTranscript rebuilds the message transcript a run showed the model,
// from its run_events rows alone; resume depends on it. events must be ordered
// by seq. The system prompt is returned separately, as llm.Request carries it.
func ReconstructTranscript(events []store.RunEvent) (system string, messages []llm.Message, err error) {
	for _, event := range events {
		switch event.Type {
		case EventRunStarted:
			var payload runStartedPayload
			if err := json.Unmarshal(event.Payload, &payload); err != nil {
				return "", nil, fmt.Errorf("decode %s payload (seq %d): %w", event.Type, event.Seq, err)
			}
			// A retried job re-claims the run and appends a fresh run_started,
			// restarting from history, so each one supersedes everything before it.
			system = payload.SystemPrompt
			messages = messages[:0]
			for _, m := range payload.History {
				messages = append(messages, llm.Message{Role: llm.Role(m.Role), Content: m.Content})
			}

		case EventLLMCall:
			var payload llmCallPayload
			if err := json.Unmarshal(event.Payload, &payload); err != nil {
				return "", nil, fmt.Errorf("decode %s payload (seq %d): %w", event.Type, event.Seq, err)
			}
			// Injected turns preceded this call.
			for _, m := range payload.InjectedMessages {
				messages = append(messages, llm.Message{Role: llm.Role(m.Role), Content: m.Content})
			}
			// A text-only response is the final answer, never fed back into the loop.
			if len(payload.ToolCalls) == 0 {
				continue
			}
			calls := make([]llm.ToolCall, 0, len(payload.ToolCalls))
			for _, tc := range payload.ToolCalls {
				calls = append(calls, llm.ToolCall{ID: tc.ID, Name: tc.Name, Arguments: tc.arguments()})
			}
			messages = append(messages, llm.Message{
				Role:      llm.RoleAssistant,
				Content:   payload.Text,
				ToolCalls: calls,
			})

		case EventToolCallFinished:
			var payload toolCallFinishedPayload
			if err := json.Unmarshal(event.Payload, &payload); err != nil {
				return "", nil, fmt.Errorf("decode %s payload (seq %d): %w", event.Type, event.Seq, err)
			}
			messages = append(messages, llm.Message{
				Role:       llm.RoleTool,
				Content:    payload.Observation,
				ToolCallID: payload.ToolCallID,
			})

		case EventContextCompaction:
			var payload contextCompactionPayload
			if err := json.Unmarshal(event.Payload, &payload); err != nil {
				return "", nil, fmt.Errorf("decode %s payload (seq %d): %w", event.Type, event.Seq, err)
			}
			// Verbatim substitution by ToolCallID. A missing tool message means a
			// corrupted log, so fail rather than resume from a wrong transcript.
			for _, entry := range payload.Compactions {
				found := false
				for i := range messages {
					if messages[i].Role == llm.RoleTool && messages[i].ToolCallID == entry.ToolCallID {
						messages[i].Content = entry.Content
						found = true
						break
					}
				}
				if !found {
					return "", nil, fmt.Errorf(
						"context_compaction (seq %d) references tool call %s not in transcript",
						event.Seq, entry.ToolCallID)
				}
			}

		default:
			// Everything else is observability. Approval events are too: proposals
			// replay via tool_call_finished and decisions via the next llm_call's
			// injected messages.
		}
	}
	return system, messages, nil
}
