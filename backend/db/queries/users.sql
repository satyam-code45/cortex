-- name: UpsertUser :one
-- Idempotent by email.
INSERT INTO users (email)
VALUES ($1)
ON CONFLICT (email) DO UPDATE SET email = EXCLUDED.email
RETURNING *;

-- name: UpsertGoogleUser :one
-- Conflict on email so an existing account gains its Google identity, not a duplicate.
INSERT INTO users (email, google_sub, name, avatar_url)
VALUES ($1, $2, $3, $4)
ON CONFLICT (email) DO UPDATE
    SET google_sub = EXCLUDED.google_sub,
        name       = EXCLUDED.name,
        avatar_url = EXCLUDED.avatar_url
RETURNING *;

-- name: GetUserPasswordByEmail :one
SELECT u.id, p.hash AS password_hash
FROM users u LEFT JOIN user_passwords p ON p.user_id = u.id
WHERE u.email = $1;

-- name: SetUserPassword :exec
INSERT INTO user_passwords (user_id, hash) VALUES ($1, $2)
ON CONFLICT (user_id) DO UPDATE SET hash = EXCLUDED.hash, updated_at = now();
