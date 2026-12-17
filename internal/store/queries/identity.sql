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
INSERT INTO identities (provider, subject, user_id, login, linked_at)
VALUES ($1, $2, $3, $4, $5);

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

-- name: ListSessions :many
-- The live sessions of the person who holds session $1, that one first.
-- shortcut: newest 100 only, no paging; a person can open at most a few
-- hundred sessions within one lifetime, and "sign out other sessions" ends
-- them all whatever is listed.
SELECT s.auth_provider, s.ip, s.user_agent, s.created_at, s.last_seen_at, s.expires_at,
       (s.id_hash = sqlc.arg(current)::bytea)::boolean AS current
FROM sessions s
WHERE s.user_id = (SELECT c.user_id FROM sessions c WHERE c.id_hash = sqlc.arg(current)::bytea)
  AND s.expires_at > sqlc.arg(now)::timestamptz
  AND s.last_seen_at >= sqlc.arg(idle_since)::timestamptz
ORDER BY current DESC, s.last_seen_at DESC
LIMIT 100;

-- name: DeleteOtherSessions :execrows
-- Ends every session of the person who holds session $1, except that one.
DELETE FROM sessions s
WHERE s.user_id = (SELECT c.user_id FROM sessions c WHERE c.id_hash = $1)
  AND s.id_hash <> $1;

-- name: ListIdentities :many
-- A user's provider accounts, oldest link first.
SELECT provider, subject, login, status, linked_at
FROM identities
WHERE user_id = $1
ORDER BY linked_at, provider;

-- name: LockUser :one
-- Linking and unlinking take this lock first, so each decides on a set of
-- accounts no other request is changing.
SELECT id FROM users WHERE id = $1 FOR UPDATE;

-- name: SetIdentityLogin :exec
UPDATE identities SET login = $3 WHERE provider = $1 AND subject = $2;

-- name: DeleteIdentity :exec
DELETE FROM identities WHERE user_id = $1 AND provider = $2;

-- name: DeleteSessionsByProvider :execrows
-- Sessions signed in with an account end when that account is unlinked.
DELETE FROM sessions WHERE user_id = $1 AND auth_provider = $2;

-- name: SetRefreshToken :exec
UPDATE identities SET refresh_token = $3 WHERE provider = $1 AND subject = $2;

-- name: LockRefreshTokens :many
-- Every stored token, locked so a sign-in cannot replace one while key
-- rotation seals it again.
SELECT provider, subject, refresh_token
FROM identities
WHERE refresh_token IS NOT NULL
ORDER BY provider, subject
FOR UPDATE;
