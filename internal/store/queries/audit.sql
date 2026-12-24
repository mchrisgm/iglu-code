-- name: LockAuditChain :exec
-- Holds the one audit chain until the transaction ends (spec §21), so two
-- instances writing at once can never fork it.
SELECT pg_advisory_xact_lock(@chain_key::bigint);

-- name: LastAuditHash :one
SELECT hash FROM audit_events ORDER BY id DESC LIMIT 1;

-- name: AsStoredJSON :one
-- JSON as jsonb gives it back, for the hash of an event to be written.
SELECT @details::jsonb AS details;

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

-- name: FindAuditEventsNewest :many
-- Events matching every filter given, newest first, older than the cursor.
-- LIKE patterns arrive escaped with backslashes. Two queries, not one with
-- a computed ORDER BY, so each walks the primary key without sorting.
SELECT * FROM audit_events
WHERE (sqlc.narg(actor)::uuid IS NULL OR actor_user_id = sqlc.narg(actor))
  AND (sqlc.narg(upn_hmac)::bytea IS NULL OR actor_upn_hmac = sqlc.narg(upn_hmac))
  AND (sqlc.narg(action_prefix)::text IS NULL OR action LIKE sqlc.narg(action_prefix) || '%')
  AND (sqlc.narg(target_type)::text IS NULL OR target_type = sqlc.narg(target_type))
  AND (sqlc.narg(target_id)::text IS NULL OR target_id = sqlc.narg(target_id))
  AND (sqlc.narg(outcome)::text IS NULL OR outcome = sqlc.narg(outcome))
  AND (sqlc.narg(from_ts)::timestamptz IS NULL OR ts >= sqlc.narg(from_ts))
  AND (sqlc.narg(to_ts)::timestamptz IS NULL OR ts < sqlc.narg(to_ts))
  AND (sqlc.narg(text)::text IS NULL OR details_json::text ILIKE '%' || sqlc.narg(text) || '%')
  AND (sqlc.narg(before_id)::bigint IS NULL OR id < sqlc.narg(before_id))
ORDER BY id DESC
LIMIT @max_rows;

-- name: FindAuditEventsOldest :many
-- As FindAuditEventsNewest, oldest first, newer than the cursor (exports).
SELECT * FROM audit_events
WHERE (sqlc.narg(actor)::uuid IS NULL OR actor_user_id = sqlc.narg(actor))
  AND (sqlc.narg(upn_hmac)::bytea IS NULL OR actor_upn_hmac = sqlc.narg(upn_hmac))
  AND (sqlc.narg(action_prefix)::text IS NULL OR action LIKE sqlc.narg(action_prefix) || '%')
  AND (sqlc.narg(target_type)::text IS NULL OR target_type = sqlc.narg(target_type))
  AND (sqlc.narg(target_id)::text IS NULL OR target_id = sqlc.narg(target_id))
  AND (sqlc.narg(outcome)::text IS NULL OR outcome = sqlc.narg(outcome))
  AND (sqlc.narg(from_ts)::timestamptz IS NULL OR ts >= sqlc.narg(from_ts))
  AND (sqlc.narg(to_ts)::timestamptz IS NULL OR ts < sqlc.narg(to_ts))
  AND (sqlc.narg(text)::text IS NULL OR details_json::text ILIKE '%' || sqlc.narg(text) || '%')
  AND (sqlc.narg(after_id)::bigint IS NULL OR id > sqlc.narg(after_id))
ORDER BY id
LIMIT @max_rows;

-- name: ExpiredAuditEvents :many
-- The oldest events, up to the first one that is not yet expired: always a
-- prefix of the chain, even if clocks put a later row slightly earlier.
SELECT * FROM audit_events
WHERE id < coalesce((SELECT min(e.id) FROM audit_events e WHERE e.ts >= @before), 9223372036854775807)
ORDER BY id LIMIT @max_rows;

-- name: AuditCheckpointBefore :one
-- The newest checkpoint for events purged before the given one.
SELECT * FROM audit_events
WHERE action = 'audit.checkpoint' AND (details_json ->> 'last_id')::bigint < @first_id::bigint
ORDER BY id DESC LIMIT 1;

-- name: PurgeAuditEvents :one
SELECT audit_purge(@upto)::bigint;

-- name: TryAuditPurgeLock :one
SELECT pg_try_advisory_xact_lock(@key::bigint);

-- name: LastAdminActions :many
-- Each person's newest successful event made with a role held whose action
-- matches. One walk back along audit_events_actor per person, so it costs
-- no more than that person's own events.
SELECT p.id::uuid AS actor_id, e.ts
FROM unnest(@actors::uuid[]) AS p(id)
CROSS JOIN LATERAL (
    SELECT a.ts FROM audit_events a
    WHERE a.actor_user_id = p.id AND a.actor_roles <> '{}' AND a.outcome = 'success' AND a.action ~ @pattern::text
    ORDER BY a.ts DESC LIMIT 1
) e;
