-- name: LockAuditChain :exec
-- Holds the one audit chain until the transaction ends (spec §21), so two
-- instances writing at once can never fork it.
SELECT pg_advisory_xact_lock(@chain_key::bigint);

-- name: LastAuditHash :one
SELECT hash FROM audit_events ORDER BY id DESC LIMIT 1;

-- name: InsertAuditEvent :one
INSERT INTO audit_events (ts, actor_user_id, actor_display_enc, actor_upn_hmac, actor_roles,
    auth_provider, session_id, action, target_type, target_id, outcome, ip_enc, user_agent_enc,
    request_id, details_json, prev_hash, hash)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17)
RETURNING id;

-- name: AuditChainPage :many
-- The chain in order, a page at a time, for verification.
SELECT * FROM audit_events WHERE id > @after_id ORDER BY id LIMIT @page_size;

-- name: InsertUserDataKey :exec
INSERT INTO user_data_keys (user_id, key_enc) VALUES ($1, $2) ON CONFLICT (user_id) DO NOTHING;

-- name: UserDataKey :one
SELECT key_enc FROM user_data_keys WHERE user_id = $1;

-- name: DeleteUserDataKey :execrows
DELETE FROM user_data_keys WHERE user_id = $1;

-- name: InsertServerKey :exec
INSERT INTO server_keys (name, key_enc) VALUES ($1, $2) ON CONFLICT (name) DO NOTHING;

-- name: ServerKey :one
SELECT key_enc FROM server_keys WHERE name = $1;
