-- name: CreatePasswordLink :exec
INSERT INTO password_links (token_hash, email, expires_at)
VALUES ($1, $2, $3);

-- name: PasswordLinkSentSince :one
-- The resend cooldown: has this address been mailed a link since $2?
SELECT EXISTS (SELECT 1 FROM password_links WHERE email = $1 AND created_at > $2);

-- name: ConsumePasswordLink :one
-- Single use: the row is gone whether or not the caller then succeeds. Every
-- other link for the address goes too, so an older email cannot be used later.
WITH used AS (
    DELETE FROM password_links p
    WHERE p.token_hash = $1 AND p.expires_at > now()
    RETURNING p.email
), others AS (
    DELETE FROM password_links o USING used WHERE o.email = used.email AND o.token_hash <> $1
)
SELECT email FROM used;

-- name: DeleteExpiredPasswordLinks :execrows
DELETE FROM password_links WHERE expires_at <= now();
