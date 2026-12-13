// Package actions owns the lifecycle of a proposed write: statuses, legal
// transitions, the dedup key, and the registry of writers. Every transition is a
// conditional UPDATE on the expected status, so the database decides races and
// a write happens at most once, only after approval.
package actions

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/google/uuid"

	"cortex/internal/tools"
)

// The status lifecycle:
//
//	pending -> approved -> executing -> executed | failed
//	pending -> rejected | expired
//
// There is no path back: a failed write may still have landed upstream, so it
// is never retried.
const (
	// StatusPending awaits a human decision; the only non-terminal entry point.
	StatusPending = "pending"
	// StatusApproved means a human said yes and an execution job is queued.
	StatusApproved = "approved"
	// StatusRejected means a human said no, with a reason. Terminal.
	StatusRejected = "rejected"
	// StatusExecuting means a job claimed the row before calling upstream, so a
	// retry finds nothing to claim.
	StatusExecuting = "executing"
	// StatusExecuted means the write landed and the result is recorded.
	StatusExecuted = "executed"
	// StatusFailed means the upstream call returned an error. Terminal.
	StatusFailed = "failed"
	// StatusExpired means nobody decided in time. Terminal; never executes.
	StatusExpired = "expired"
)

// ExpiredObservation is what the agent is told about a timed-out proposal. Shared
// by the hourly sweep and the approve endpoint so both look identical to the agent.
const ExpiredObservation = "expired: nobody approved or rejected it within the time limit, " +
	"so it was never carried out"

// transitions is the legal-move table, keyed by current status. The conditional
// UPDATEs enforce it; tests check against it.
var transitions = map[string][]string{
	StatusPending:   {StatusApproved, StatusRejected, StatusExpired},
	StatusApproved:  {StatusExecuting},
	StatusExecuting: {StatusExecuted, StatusFailed},
	StatusRejected:  nil,
	StatusExecuted:  nil,
	StatusFailed:    nil,
	StatusExpired:   nil,
}

// CanTransition reports whether from -> to is a legal move.
func CanTransition(from, to string) bool {
	for _, allowed := range transitions[from] {
		if allowed == to {
			return true
		}
	}
	return false
}

// Terminal reports whether a status can never change again.
func Terminal(status string) bool {
	_, known := transitions[status]
	return known && len(transitions[status]) == 0
}

// IdempotencyKey derives the unique key for a proposal from the run, action and
// canonical payload. A retried agent-run job re-proposes the same write, and the
// collision plus ON CONFLICT DO NOTHING returns the original row instead of a
// duplicate. Including the run id lets a later run propose the same write afresh.
func IdempotencyKey(runID uuid.UUID, action string, payload []byte) (string, error) {
	canonical, err := tools.CanonicalJSON(payload)
	if err != nil {
		return "", fmt.Errorf("actions: canonicalize payload for idempotency key: %w", err)
	}
	sum := sha256.Sum256([]byte(runID.String() + "|" + action + "|" + canonical))
	return hex.EncodeToString(sum[:]), nil
}

// Expired reports whether a proposal made at proposedAt has passed its time
// limit. A ttl of zero or less disables expiry.
func Expired(proposedAt time.Time, ttl time.Duration, now time.Time) bool {
	if ttl <= 0 {
		return false
	}
	return now.Sub(proposedAt) >= ttl
}

// Cutoff is the oldest proposed_at a pending action may have and still be
// decidable. It goes into the approve query so the TTL and status checks are one
// predicate, with no race between them. ttl <= 0 returns the zero time (no expiry).
func Cutoff(ttl time.Duration, now time.Time) time.Time {
	if ttl <= 0 {
		return time.Time{}
	}
	return now.Add(-ttl)
}

// Registry resolves an approved action name to its Writer. Built per user at
// execution time since writers hold that user's credentials. An unknown name is a
// failed action, not a panic: queued approvals can outlive a removed tool.
type Registry struct {
	byAction map[string]tools.Writer
}

// NewRegistry builds a registry from the given writers, rejecting duplicate
// action names, which would silently shadow one another.
func NewRegistry(writers ...tools.Writer) (*Registry, error) {
	r := &Registry{byAction: make(map[string]tools.Writer, len(writers))}
	for _, w := range writers {
		action := w.Action()
		if action == "" {
			return nil, fmt.Errorf("actions: a writer has an empty action name")
		}
		if _, exists := r.byAction[action]; exists {
			return nil, fmt.Errorf("actions: duplicate writer for action %q", action)
		}
		r.byAction[action] = w
	}
	return r, nil
}

// Get returns the Writer for an action name.
func (r *Registry) Get(action string) (tools.Writer, bool) {
	w, ok := r.byAction[action]
	return w, ok
}

// Len reports how many writers are registered.
func (r *Registry) Len() int { return len(r.byAction) }
