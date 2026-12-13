-- name: InsertAgentRun :one
INSERT INTO agent_runs (conversation_id, query, status, model, sources)
VALUES ($1, $2, $3, $4, $5)
RETURNING *;

-- name: CompleteAgentRun :one
UPDATE agent_runs
SET status        = 'completed',
    answer        = $2,
    latency_ms    = $3,
    input_tokens  = $4,
    output_tokens = $5,
    finished_at   = now()
WHERE id = $1
RETURNING *;

-- name: FailAgentRun :one
UPDATE agent_runs
SET status      = 'failed',
    error       = $2,
    latency_ms  = $3,
    finished_at = now()
WHERE id = $1
RETURNING *;

-- name: GetAgentRunForUser :one
-- Ownership via the conversation join; the id comes from the caller.
SELECT r.* FROM agent_runs r
         JOIN conversations c ON c.id = r.conversation_id
WHERE r.id = $1 AND c.user_id = $2;

-- name: GetAgentRunOwner :one
-- Runs have no user_id; the worker needs the owner to load their LLM key.
SELECT c.user_id FROM agent_runs r
         JOIN conversations c ON c.id = r.conversation_id
WHERE r.id = $1;

-- name: GetAgentRunSources :one
-- NULL means all sources.
SELECT sources FROM agent_runs WHERE id = $1;

-- name: CountUserRunsSince :one
-- Per-user rate limit: upstream API quotas are shared even when LLM spend isn't.
SELECT count(*) FROM agent_runs r
         JOIN conversations c ON c.id = r.conversation_id
WHERE c.user_id = $1 AND r.created_at > $2;

-- name: StartAgentRun :one
-- Admits 'running' so a retried job can reclaim; terminal runs return no rows (skip).
UPDATE agent_runs
SET status = 'running'
WHERE id = $1
  AND status IN ('pending', 'running')
RETURNING *;

-- name: PauseAgentRun :one
-- running -> awaiting_approval. finished_at stays NULL; tokens are stored so the
-- cost is visible while paused.
UPDATE agent_runs
SET status        = 'awaiting_approval',
    input_tokens  = $2,
    output_tokens = $3
WHERE id = $1
  AND status = 'running'
RETURNING *;

-- name: ResumeAgentRun :one
-- awaiting_approval -> running. Admits 'running' so a retried resume job can
-- reclaim; terminal runs match nothing.
UPDATE agent_runs
SET status = 'running'
WHERE id = $1
  AND status IN ('awaiting_approval', 'running')
RETURNING *;

-- name: GetAgentRun :one
SELECT * FROM agent_runs WHERE id = $1;

-- name: LockAgentRunForSettlement :one
-- Serializes settle-and-resume per run. Under READ COMMITTED two concurrent
-- settlements each see the other as outstanding and neither enqueues a resume.
-- A row lock (not advisory) is released by COMMIT, so nothing can leak.
SELECT id FROM agent_runs WHERE id = $1 FOR UPDATE;

-- name: ListResumableStalledRuns :many
-- Backstop: paused runs with nothing left to decide. Ordered by id for
-- deterministic lock order.
SELECT r.id FROM agent_runs r
WHERE r.status = 'awaiting_approval'
  AND NOT EXISTS (
    SELECT 1 FROM agent_actions a
    WHERE a.agent_run_id = r.id
      AND a.status IN ('pending', 'approved', 'executing')
  )
ORDER BY r.id
LIMIT $1;

-- name: ListActiveRunsByUser :many
-- In-progress runs per conversation, newest first, so the UI can reattach.
-- Recent only, so a run with a dead worker doesn't look live forever.
-- ponytail: 30-minute cut-off; a reaper that fails orphaned runs would make it exact.
SELECT r.id, r.conversation_id
FROM agent_runs r
JOIN conversations c ON c.id = r.conversation_id
WHERE c.user_id = $1
  AND r.status IN ('pending', 'running', 'awaiting_approval')
  AND (r.status = 'awaiting_approval' OR r.created_at > now() - interval '30 minutes')
ORDER BY r.created_at DESC;
