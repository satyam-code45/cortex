-- name: InsertRunEvent :one
-- seq computed here: a resumed or retried run doesn't know how far the transcript got.
INSERT INTO run_events (agent_run_id, seq, type, payload)
SELECT $1, coalesce(max(seq), 0) + 1, $2, $3
FROM run_events
WHERE agent_run_id = $1
RETURNING *;

-- name: ListRunEventsByRun :many
-- By seq: events in one transaction can share a timestamp.
SELECT * FROM run_events
WHERE agent_run_id = $1
ORDER BY seq;

-- name: ListRunEventsByRunAfterSeq :many
-- SSE incremental read; $2 = 0 returns the full transcript.
SELECT * FROM run_events
WHERE agent_run_id = $1
  AND seq > $2
ORDER BY seq;

-- name: LockRunEvents :exec
-- Serializes appends per run until the transaction ends; otherwise concurrent
-- inserts can compute the same max(seq)+1.
SELECT pg_advisory_xact_lock(hashtextextended('cortex.run_events:' || sqlc.arg(agent_run_id)::uuid::text, 0));
