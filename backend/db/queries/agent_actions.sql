-- name: InsertAgentAction :one
-- DO NOTHING, not upsert: a retried run re-proposes identically and the existing
-- (possibly decided) row must win. No rows returned means fetch and reuse it.
INSERT INTO agent_actions (agent_run_id, user_id, source, action, proposed_payload, idempotency_key)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (idempotency_key) DO NOTHING
RETURNING *;

-- name: GetAgentActionByIdempotencyKey :one
SELECT * FROM agent_actions WHERE idempotency_key = $1;

-- name: GetAgentActionForUser :one
-- Ownership check lives in the predicate; the id comes from the caller.
SELECT * FROM agent_actions WHERE id = $1 AND user_id = $2;

-- name: ApproveAgentAction :one
-- pending -> approved, storing the payload that will execute.
-- Ownership guard in the WHERE.
-- Status guard: concurrent approvals, only one matches.
-- TTL in the same predicate to avoid a check-then-write race; $4 is the cutoff.
UPDATE agent_actions
SET status       = 'approved',
    final_payload = $2,
    decided_by   = $3,
    decided_at   = now()
WHERE id = $1
  AND user_id = sqlc.arg(user_id)
  AND status = 'pending'
  AND proposed_at > $4
RETURNING *;

-- name: RejectAgentAction :one
-- pending -> rejected. The run continues and the agent is told the reason.
UPDATE agent_actions
SET status        = 'rejected',
    reject_reason = $2,
    decided_by    = $3,
    decided_at    = now()
WHERE id = $1
  AND user_id = sqlc.arg(user_id)
  AND status = 'pending'
RETURNING *;

-- name: BeginExecutingAgentAction :one
-- approved -> executing. Compare-and-set claim before calling upstream, so a
-- retried or duplicate job matches nothing and sends nothing.
UPDATE agent_actions
SET status = 'executing'
WHERE id = $1
  AND status = 'approved'
RETURNING *;

-- name: FinishAgentAction :one
-- executing -> executed.
UPDATE agent_actions
SET status      = 'executed',
    result      = $2,
    executed_at = now()
WHERE id = $1
  AND status = 'executing'
RETURNING *;

-- name: FailAgentAction :one
-- executing -> failed. Terminal: the write may have landed upstream, so never retry.
UPDATE agent_actions
SET status      = 'failed',
    error       = $2,
    result      = sqlc.narg(result),
    executed_at = now()
WHERE id = $1
  AND status = 'executing'
RETURNING *;

-- name: ExpireAgentAction :one
-- pending -> expired.
UPDATE agent_actions
SET status     = 'expired',
    decided_at = now()
WHERE id = $1
  AND status = 'pending'
RETURNING *;

-- name: ListAgentActionsByRun :many
SELECT * FROM agent_actions WHERE agent_run_id = $1 ORDER BY proposed_at, id;

-- name: CountUnsettledActionsByRun :one
-- Includes approved/executing so a run resumes only after writes finish and can
-- report the real outcome.
SELECT count(*) FROM agent_actions
WHERE agent_run_id = $1
  AND status IN ('pending', 'approved', 'executing');

-- name: GetAgentAction :one
-- No owner check: for the execution job only. User endpoints use GetAgentActionForUser.
SELECT * FROM agent_actions WHERE id = $1;

-- name: FailInterruptedAgentAction :one
-- executing -> failed when the worker died mid-write: outcome unknown, never retry.
UPDATE agent_actions
SET status      = 'failed',
    error       = $2,
    executed_at = now()
WHERE id = $1
  AND status = 'executing'
RETURNING *;

-- name: ListAgentActionsForUser :many
SELECT * FROM agent_actions
WHERE user_id = $1
ORDER BY proposed_at DESC, id
LIMIT $2;

-- name: CountExecutedActionsSince :one
-- Hourly write limit, windowed on when the write went out (not proposed_at, which
-- would let aged approvals bypass it). In-flight rows fall back to decided_at.
SELECT count(*) FROM agent_actions
WHERE user_id = $1
  AND COALESCE(executed_at, decided_at) > sqlc.arg(since)
  AND status IN ('executing', 'executed');

-- name: ListExpiredPendingActions :many
-- Pending rows past the TTL cutoff ($1).
SELECT * FROM agent_actions
WHERE status = 'pending' AND proposed_at <= $1
ORDER BY proposed_at
LIMIT $2;

-- name: SetUserConnectionWrites :execrows
-- Zero rows means no such connection (404).
UPDATE user_connections
SET writes_enabled = $3, updated_at = now()
WHERE user_id = $1 AND source = $2;

-- name: CountInFlightActionsByRun :one
-- Approved but unsettled actions keep a paused run's event stream open.
SELECT count(*) FROM agent_actions
WHERE agent_run_id = $1
  AND status IN ('approved', 'executing');
