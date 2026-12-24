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
-- first. An account at a provider that is no longer the company sign-in is none.
SELECT id, email_normalised, coalesce(invited_by::text, '')::text AS invited_by FROM pending_users
WHERE status = 'pending' AND (resolved_oid IS NULL OR (resolved_oid LIKE 'scim:%') <> (company_provider() = 'oidc')) AND (last_lookup_at IS NULL OR last_lookup_at < @before)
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

-- name: OpenPendingByOID :one
-- The open record the directory lookup tied to this Entra account, or SCIM record.
SELECT id FROM pending_users WHERE status = 'pending' AND resolved_oid = @oid FOR UPDATE;

-- name: OpenPendingByEmail :one
-- An open, email-only record for one of these addresses: a record the
-- directory tied to another account is never claimed by email, unless that
-- account is at a provider that is no longer the company sign-in.
SELECT id FROM pending_users
WHERE status = 'pending' AND (resolved_oid IS NULL OR (resolved_oid LIKE 'scim:%') <> (company_provider() = 'oidc')) AND email_normalised = ANY(@emails::text[])
ORDER BY created_at LIMIT 1 FOR UPDATE;

-- name: OpenPendingByGitHub :one
SELECT id FROM pending_users WHERE status = 'pending' AND github_login = @login FOR UPDATE;

-- name: ClaimPendingUser :one
-- Never twice: only an open record is claimed.
UPDATE pending_users SET status = 'claimed', claimed_user_id = @user_id, claimed_at = @now, match_method = @method,
    applied_at = CASE WHEN active_from IS NULL OR active_from <= @today::date THEN @now::timestamptz END,
    version = version + 1, updated_at = @now
WHERE id = @id AND status = 'pending'
RETURNING (applied_at IS NOT NULL)::boolean AS applied, invited_by, expires_at;

-- name: ApplyPendingMemberships :exec
-- The record's groups become the user's, ending at the earlier of the
-- group's own end and the record's.
INSERT INTO group_members (group_id, user_id, expires_at, added_by)
SELECT m.group_id, p.claimed_user_id,
    CASE WHEN m.expires_at IS NULL THEN p.expires_at WHEN p.expires_at IS NULL THEN m.expires_at ELSE least(m.expires_at, p.expires_at) END,
    p.invited_by
FROM pending_memberships m JOIN pending_users p ON p.id = m.pending_user_id
WHERE p.id = @id AND p.claimed_user_id IS NOT NULL
ON CONFLICT (group_id, user_id) DO NOTHING;

-- name: ApplyPendingRoles :exec
INSERT INTO role_assignments (role_id, principal_type, principal_id, scope_json, expires_at, reason, created_by)
SELECT a.role_id, 'user', p.claimed_user_id::text, a.scope_json, p.expires_at, 'Set up before their first sign-in', p.invited_by
FROM pending_role_assignments a JOIN pending_users p ON p.id = a.pending_user_id
WHERE p.id = @id AND p.claimed_user_id IS NOT NULL;

-- name: PendingDueToApply :many
-- Claimed records whose start date has come.
SELECT id FROM pending_users
WHERE status = 'claimed' AND applied_at IS NULL AND claimed_user_id IS NOT NULL
    AND active_from <= @today::date
FOR UPDATE SKIP LOCKED;

-- name: MarkPendingApplied :exec
UPDATE pending_users SET applied_at = @now, updated_at = @now WHERE id = @id;

-- name: StartsOn :one
-- A claimed record whose start date has not come: the welcome page shows it.
SELECT active_from, welcome_note FROM pending_users
WHERE claimed_user_id = @user_id AND status = 'claimed' AND applied_at IS NULL
ORDER BY claimed_at DESC LIMIT 1;

-- name: PendingMembersOf :many
-- The open invitations into a group, by email.
SELECT p.id, p.email_normalised, p.display_name, p.active_from, m.expires_at
FROM pending_memberships m JOIN pending_users p ON p.id = m.pending_user_id
WHERE m.group_id = @group_id AND p.status = 'pending'
ORDER BY p.email_normalised;

-- name: PendingMemberCounts :many
-- How many open invitations each group has.
SELECT m.group_id, count(*) AS n
FROM pending_memberships m JOIN pending_users p ON p.id = m.pending_user_id
WHERE p.status = 'pending'
GROUP BY m.group_id;

-- name: OpenPendingIDByEmail :one
SELECT id FROM pending_users WHERE status = 'pending' AND email_normalised = @email;

-- name: AddPendingGroup :exec
-- A further group on an open invitation; the group's end is replaced.
WITH ins AS (
    INSERT INTO pending_memberships (pending_user_id, group_id, expires_at) VALUES (@id, @group_id, @expires_at)
    ON CONFLICT (pending_user_id, group_id) DO UPDATE SET expires_at = excluded.expires_at
)
UPDATE pending_users SET version = version + 1, updated_at = now() WHERE id = @id AND status = 'pending';

-- name: ExpirePending :many
-- Open records nobody claimed in time.
UPDATE pending_users SET status = 'expired', version = version + 1, updated_at = @now
WHERE status = 'pending' AND created_at <= @before
RETURNING id, email_normalised;

-- name: PendingLapsed :many
-- Claimed people whose invitation's access has ended and whom nothing else
-- gives access now: no membership (direct or linked), role or grant.
SELECT p.id, p.claimed_user_id FROM pending_users p
JOIN users u ON u.id = p.claimed_user_id AND u.status = 'active'
WHERE p.status = 'claimed' AND p.expires_at <= @now AND p.lapsed_at IS NULL
  AND NOT EXISTS (SELECT 1 FROM group_members m WHERE m.user_id = u.id AND (m.expires_at IS NULL OR m.expires_at > @now))
  AND NOT EXISTS (SELECT 1 FROM group_external_links l
                  JOIN external_groups e ON e.provider = l.provider AND e.group_id = l.group_ref
                  JOIN identities i ON i.provider = e.provider AND i.subject = e.subject
                  WHERE i.user_id = u.id)
  AND NOT EXISTS (SELECT 1 FROM role_assignments a WHERE a.principal_type = 'user' AND a.principal_id = u.id::text
                  AND (a.expires_at IS NULL OR a.expires_at > @now))
  AND NOT EXISTS (SELECT 1 FROM grants g WHERE g.user_id = u.id AND g.expires_at > @now)
FOR UPDATE OF p SKIP LOCKED;

-- name: MarkPendingLapsed :exec
UPDATE pending_users SET lapsed_at = @now, updated_at = @now WHERE id = @id;

-- name: RemovePendingMembership :execrows
-- An access review or a group's owner removed an invitation into a group. The
-- new version stops an edit opened before from putting the group back.
WITH gone AS (
    DELETE FROM pending_memberships m USING pending_users p
    WHERE p.id = m.pending_user_id AND p.status = 'pending' AND m.pending_user_id = @pending_user_id AND m.group_id = @group_id
    RETURNING m.pending_user_id
)
UPDATE pending_users SET version = version + 1, updated_at = now() WHERE id IN (SELECT pending_user_id FROM gone);

-- name: RemovePendingRolesReviewed :execrows
-- An access review took the pre-assigned roles off an open invitation.
WITH gone AS (
    DELETE FROM pending_role_assignments r USING pending_users p
    WHERE p.id = r.pending_user_id AND p.status = 'pending' AND r.pending_user_id = @pending_user_id
    RETURNING r.pending_user_id
)
UPDATE pending_users SET version = version + 1, updated_at = now() WHERE id IN (SELECT pending_user_id FROM gone);

-- name: GroupOnboardingOf :many
-- The onboarding settings of these groups, by name (spec §4.2).
SELECT id, name, coalesce(default_persona, '')::text AS default_persona, welcome_message, onboarding_tutorials, tour_mandatory
FROM groups WHERE id = ANY(@group_ids::uuid[]) ORDER BY lower(name), id;

-- name: UserFirstDay :one
-- A person's persona, the groups they are in, and the note on the
-- invitation they claimed, if any. Before the start date of that invitation
-- its groups count too: they are what the person is learning for (§4.2).
SELECT coalesce(u.persona, '')::text AS persona,
    coalesce((SELECT array_agg(g.id) FROM (
        SELECT g AS id FROM member_groups_of(u.id) AS g
        UNION
        SELECT m.group_id FROM pending_users p JOIN pending_memberships m ON m.pending_user_id = p.id
        WHERE p.claimed_user_id = u.id AND p.status = 'claimed' AND p.applied_at IS NULL
            AND (m.expires_at IS NULL OR m.expires_at > now())
    ) AS g), '{}')::uuid[] AS group_ids,
    coalesce((SELECT p.welcome_note FROM pending_users p WHERE p.claimed_user_id = u.id ORDER BY p.claimed_at DESC LIMIT 1), '')::text AS welcome_note
FROM users u WHERE u.id = @id;

-- name: SetPersonaFromInvitation :exec
-- At the claim: the invitation's persona, else the first default persona
-- among its groups by name (spec §4.2).
UPDATE users u SET persona = coalesce(p.persona, (
    SELECT g.default_persona FROM pending_memberships m JOIN groups g ON g.id = m.group_id
    WHERE m.pending_user_id = p.id AND g.default_persona IS NOT NULL ORDER BY lower(g.name), g.id LIMIT 1))
FROM pending_users p WHERE p.id = @id AND u.id = p.claimed_user_id AND u.persona IS NULL;
