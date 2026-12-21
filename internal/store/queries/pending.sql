-- name: PendingUsers :many
-- Every record, open ones first, newest first, with who invited them.
SELECT sqlc.embed(p), coalesce(u.display_name, '') AS invited_by_name
FROM pending_users p LEFT JOIN users u ON u.id = p.invited_by
ORDER BY p.status <> 'pending', p.created_at DESC
LIMIT 1000;

-- name: PendingUser :one
SELECT sqlc.embed(p), coalesce(u.display_name, '') AS invited_by_name
FROM pending_users p LEFT JOIN users u ON u.id = p.invited_by
WHERE p.id = @id;

-- name: PendingMemberships :many
-- The groups of the given records, by group name.
SELECT m.pending_user_id, m.group_id, g.name AS group_name, m.expires_at
FROM pending_memberships m JOIN groups g ON g.id = m.group_id
WHERE m.pending_user_id = ANY(@ids::uuid[])
ORDER BY g.name;

-- name: PendingRoles :many
SELECT a.id, a.pending_user_id, a.role_id, r.name AS role_name, a.scope_json
FROM pending_role_assignments a JOIN roles r ON r.id = a.role_id
WHERE a.pending_user_id = ANY(@ids::uuid[])
ORDER BY r.name;

-- name: InsertPendingUser :one
INSERT INTO pending_users (email_normalised, github_login, persona, welcome_note, note, active_from, expires_at, invited_by)
VALUES (@email_normalised, @github_login, @persona, @welcome_note, @note, @active_from, @expires_at, @invited_by)
RETURNING id;

-- name: UpdatePendingUser :one
-- Changes an open record; the email stays (a new email is a new record).
UPDATE pending_users SET github_login = @github_login, persona = @persona, welcome_note = @welcome_note, note = @note,
    active_from = @active_from, expires_at = @expires_at, version = version + 1, updated_at = now()
WHERE id = @id AND version = @version AND status = 'pending'
RETURNING id;

-- name: ClearPendingMemberships :exec
DELETE FROM pending_memberships WHERE pending_user_id = @pending_user_id;

-- name: AddPendingMembership :exec
INSERT INTO pending_memberships (pending_user_id, group_id, expires_at) VALUES (@pending_user_id, @group_id, @expires_at);

-- name: ClearPendingRoles :exec
DELETE FROM pending_role_assignments WHERE pending_user_id = @pending_user_id;

-- name: AddPendingRole :exec
INSERT INTO pending_role_assignments (pending_user_id, role_id, scope_json) VALUES (@pending_user_id, @role_id, @scope_json);

-- name: RevokePendingUser :one
UPDATE pending_users SET status = 'revoked', version = version + 1, updated_at = now()
WHERE id = @id AND status = 'pending'
RETURNING id;

-- name: RecordPendingLookup :exec
-- Stores a directory lookup: found sets the object ID and name, the rest
-- only the result. A found account another open record holds is not taken.
UPDATE pending_users SET lookup_result = @result::text, last_lookup_at = now(),
    resolved_oid = CASE WHEN @result::text = 'found' THEN @oid::text ELSE resolved_oid END,
    display_name = CASE WHEN @result::text = 'found' THEN @display_name::text ELSE display_name END,
    department = CASE WHEN @result::text = 'found' THEN @department::text ELSE department END
WHERE id = @id AND status = 'pending';

-- name: PendingToLookUp :many
-- Open records the directory has not found yet, least recently looked up
-- first.
SELECT id, email_normalised FROM pending_users
WHERE status = 'pending' AND resolved_oid IS NULL AND (last_lookup_at IS NULL OR last_lookup_at < @before)
ORDER BY last_lookup_at NULLS FIRST
LIMIT @max;

-- name: IdentityUser :one
-- The user an account belongs to, NULL when nobody has it.
SELECT (SELECT user_id FROM identities WHERE provider = @provider AND subject = @subject)::uuid AS user_id;

-- name: UserWithEmail :one
-- Whether someone who already uses Iglu has this email (case-insensitive).
SELECT EXISTS (SELECT 1 FROM users WHERE lower(email) = @email::text AND merged_into IS NULL) AS taken;

-- name: OpenPendingWithOID :one
-- Whether another open record already holds the directory account.
SELECT EXISTS (SELECT 1 FROM pending_users WHERE status = 'pending' AND resolved_oid = @oid AND id IS DISTINCT FROM sqlc.narg(other)::uuid) AS taken;
