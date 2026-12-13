-- name: InsertMessage :one
-- agent_run_id is set only on assistant answers, linking them to the trace.
INSERT INTO messages (conversation_id, role, content, agent_run_id)
VALUES ($1, $2, $3, $4)
RETURNING *;

-- name: ListMessagesByConversation :many
SELECT * FROM messages
WHERE conversation_id = $1
ORDER BY created_at, id;
