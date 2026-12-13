-- name: UpsertUserConnection :one
-- Reconnecting replaces the credential and clears any error state.
INSERT INTO user_connections (user_id, source, credentials_ciphertext, identity)
VALUES ($1, $2, $3, $4)
ON CONFLICT (user_id, source) DO UPDATE
    SET credentials_ciphertext = excluded.credentials_ciphertext,
        identity               = excluded.identity,
        status                 = 'active',
        last_error             = NULL,
        updated_at             = now()
RETURNING *;

-- name: GetUserConnection :one
SELECT * FROM user_connections WHERE user_id = $1 AND source = $2;

-- name: ListUserConnections :many
SELECT * FROM user_connections WHERE user_id = $1 ORDER BY source;

-- name: DeleteUserConnection :execrows
DELETE FROM user_connections WHERE user_id = $1 AND source = $2;

-- name: SetUserConnectionError :exec
UPDATE user_connections
SET status = 'error', last_error = $3, updated_at = now()
WHERE user_id = $1 AND source = $2;

-- name: SetUserDemoWorkspace :exec
UPDATE users SET use_demo_workspace = $2 WHERE id = $1;

-- name: GetUserDemoWorkspace :one
SELECT use_demo_workspace FROM users WHERE id = $1;

-- name: SwapUserConnectionCredentials :execrows
-- Compare-and-swap on the ciphertext for refresh-token rotation. Zero rows means
-- someone else changed it first; don't overwrite.
UPDATE user_connections
SET credentials_ciphertext = sqlc.arg(new_ciphertext)
WHERE user_id = sqlc.arg(user_id) AND source = sqlc.arg(source)
  AND credentials_ciphertext = sqlc.arg(old_ciphertext);
