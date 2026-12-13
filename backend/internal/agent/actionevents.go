package agent

import (
	"context"
	"time"

	"github.com/google/uuid"

	"cortex/internal/store"
)

// Approval-gate events written from outside the loop (HTTP handler, write job).
// Payload structs stay private here so they cannot drift from the replay.

// RecordActionDecided appends the event for a human's approve or reject.
// edited is stored, not derived, so "did a person change this?" survives
// payload compaction.
func RecordActionDecided(
	ctx context.Context,
	q store.Querier,
	runID, actionID uuid.UUID,
	action, status, reason string,
	decidedBy *uuid.UUID,
	decidedAt time.Time,
	edited bool,
) error {
	return appendEvent(ctx, q, runID, EventActionDecided, actionDecidedPayload{
		ActionID:  actionID,
		Action:    action,
		Status:    status,
		Reason:    reason,
		DecidedBy: decidedBy,
		DecidedAt: decidedAt.UTC(),
		Edited:    edited,
	})
}

// RecordActionExecuted appends the event for a write that landed.
func RecordActionExecuted(
	ctx context.Context,
	q store.Querier,
	runID, actionID uuid.UUID,
	action, summary string,
	result map[string]any,
) error {
	return appendEvent(ctx, q, runID, EventActionExecuted, actionExecutedPayload{
		ActionID: actionID,
		Action:   action,
		Summary:  summary,
		Result:   result,
	})
}

// RecordActionFailed appends the event for an approved write that did not happen.
func RecordActionFailed(
	ctx context.Context,
	q store.Querier,
	runID, actionID uuid.UUID,
	action, errText string,
) error {
	return appendEvent(ctx, q, runID, EventActionFailed, actionFailedPayload{
		ActionID: actionID,
		Action:   action,
		Error:    errText,
	})
}
