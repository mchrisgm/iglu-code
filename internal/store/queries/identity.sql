-- name: GetIdentity :one
SELECT i.user_id, i.status AS identity_status, u.status AS user_status
FROM identities i
JOIN users u ON u.id = i.user_id
WHERE i.provider = $1 AND i.subject = $2;

-- name: CreateUser :one
INSERT INTO users (display_name, email, last_login_at)
VALUES ($1, $2, $3)
RETURNING id;

-- name: CreateIdentity :exec
INSERT INTO identities (provider, subject, user_id, login)
VALUES ($1, $2, $3, $4);

-- name: RecordLogin :exec
-- The provider is the source of the name, e-mail and login, so each sign-in
-- refreshes them.
WITH renamed AS (
    UPDATE identities SET login = sqlc.arg(login)
    WHERE provider = sqlc.arg(provider) AND subject = sqlc.arg(subject)
)
UPDATE users
SET display_name = sqlc.arg(display_name), email = sqlc.arg(email), last_login_at = sqlc.arg(at)
WHERE id = sqlc.arg(user_id);

-- name: CreateSession :exec
INSERT INTO sessions (id_hash, user_id, auth_provider, ip, user_agent, created_at, last_seen_at, expires_at)
VALUES ($1, $2, $3, $4, $5, $6, $6, $7);

-- name: GetSession :one
SELECT s.user_id, s.auth_provider, s.created_at, s.last_seen_at, s.expires_at,
       u.display_name, u.email, u.status AS user_status
FROM sessions s
JOIN users u ON u.id = s.user_id
WHERE s.id_hash = $1;

-- name: TouchSession :exec
UPDATE sessions SET last_seen_at = $2 WHERE id_hash = $1;

-- name: DeleteSession :exec
DELETE FROM sessions WHERE id_hash = $1;

-- name: DeleteExpiredSessions :execrows
DELETE FROM sessions WHERE expires_at < $1 OR last_seen_at < $2;
