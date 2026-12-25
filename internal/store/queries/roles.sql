-- name: UpsertBuiltinRole :one
-- Returns no row when a custom role already has the name.
INSERT INTO roles (name, description, permissions_json, is_builtin)
VALUES (@name, @description, @permissions_json, true)
ON CONFLICT (name) DO UPDATE
SET description = EXCLUDED.description,
    permissions_json = EXCLUDED.permissions_json,
    version = roles.version + CASE
        WHEN (roles.description, roles.permissions_json) IS DISTINCT FROM (EXCLUDED.description, EXCLUDED.permissions_json) THEN 1
        ELSE 0
    END
WHERE roles.is_builtin
RETURNING id;

-- name: DeleteRoleParents :exec
DELETE FROM role_parents WHERE role_id = $1;

-- name: AddRoleParents :exec
INSERT INTO role_parents (role_id, parent_role_id)
SELECT @role_id, unnest(@parent_ids::uuid[]);

-- name: ListRoles :many
SELECT id, name, description, permissions_json, is_builtin, version FROM roles ORDER BY name;

-- name: ListRoleParents :many
SELECT role_id, parent_role_id FROM role_parents ORDER BY role_id, parent_role_id;

-- name: AssignmentsForUser :many
-- The assignments that count for an active user right now: their own, and
-- those of groups their active account at the company sign-in holds. A
-- GitHub team never matches (spec §4.1, §35.1). An eligible assignment counts only while this
-- person has it activated, or when as_activated asks what they could do with
-- every eligible role switched on (an approved change of theirs, §13.1).
SELECT a.id, a.role_id, a.principal_type, a.principal_id, a.scope_json
FROM role_assignments a
JOIN users u ON u.id = @user_id AND u.status = 'active'
WHERE (NOT a.eligible OR @as_activated::bool OR EXISTS (
        SELECT 1 FROM role_activations x
        WHERE x.assignment_id = a.id AND x.user_id = u.id AND x.activated_at <= @at AND x.expires_at > @at
    ))
  AND (a.expires_at IS NULL OR a.expires_at > @at)
  AND (
    (a.principal_type = 'user' AND a.principal_id = u.id::text)
    OR (a.principal_type = (SELECT company_group_type()) AND EXISTS (
        SELECT 1
        FROM identities i
        JOIN external_groups g ON g.provider = i.provider AND g.subject = i.subject
        WHERE i.user_id = u.id AND i.provider = (SELECT company_provider()) AND i.status = 'active'
          AND g.group_id = a.principal_id
    ))
    OR (a.principal_type = 'iglu_group' AND a.principal_id IN (SELECT g::text FROM role_groups_of(u.id) AS g))
  )
ORDER BY a.created_at, a.id;

-- name: MarkImported :execrows
-- One row the first time, none after.
INSERT INTO first_start_imports (name) VALUES ($1) ON CONFLICT (name) DO NOTHING;

-- name: AssignBuiltinRoleToProviderGroup :execrows
INSERT INTO role_assignments (role_id, principal_type, principal_id, reason, eligible)
SELECT id, @principal_type, @group_id, @reason, @eligible FROM roles WHERE name = @role AND is_builtin;

-- name: AssignBuiltinRolesToOwner :execrows
-- The owner of a home has every permission (extension spec §44.1).
INSERT INTO role_assignments (role_id, principal_type, principal_id, reason)
SELECT id, 'user', @owner_id::text, 'The owner of this Iglu' FROM roles WHERE name = ANY(@roles::text[]) AND is_builtin;

-- name: ListStandingProviderGroupAssignments :many
-- What ROLE_MAP can express: built-in roles held by a provider's groups, for
-- the whole organisation, always on and with no end date.
SELECT r.name AS role, a.principal_type, a.principal_id AS group_id
FROM role_assignments a
JOIN roles r ON r.id = a.role_id
WHERE a.principal_type IN ('entra_group', 'oidc_group') AND r.is_builtin AND NOT a.eligible
  AND a.expires_at IS NULL AND a.scope_json ->> 'type' = 'global';

-- name: CompanyLogin :one
-- The sign-in name of an active user's active account at the company sign-in.
SELECT i.login
FROM identities i
JOIN users u ON u.id = i.user_id AND u.status = 'active'
WHERE i.user_id = $1 AND i.provider = (SELECT company_provider()) AND i.status = 'active';

-- name: EmergencyName :one
-- What the emergency admin list calls an active user's active account at the
-- company sign-in: oidc:<sub>, or a Microsoft sign-in name in lower case.
SELECT (CASE WHEN i.provider = 'oidc' THEN 'oidc:' || substr(i.subject, length(i.issuer) + 2) ELSE lower(i.login) END)::text
FROM identities i
JOIN users u ON u.id = i.user_id AND u.status = 'active'
WHERE i.user_id = $1 AND i.provider = (SELECT company_provider()) AND i.status = 'active';

-- name: CreateRole :one
INSERT INTO roles (name, description, permissions_json) VALUES ($1, $2, $3) RETURNING id;

-- name: UpdateRole :exec
UPDATE roles SET name = $2, description = $3, permissions_json = $4, version = version + 1
WHERE id = $1 AND NOT is_builtin;

-- name: CountRoleAssignments :one
-- Every assignment, also expired and eligible ones: each still names the role.
SELECT count(*) FROM role_assignments WHERE role_id = $1;

-- name: DeleteRole :exec
DELETE FROM roles WHERE id = $1 AND NOT is_builtin;

-- name: ListAssignments :many
-- Every assignment, oldest first. For a person, their name and the sign-in
-- name of their active company account come along; for an Iglu group or one of
-- the SCIM directory, its name. A group gives nothing while it is of a provider
-- that is not the company sign-in, or not from where groups come from now.
SELECT a.id, a.role_id, r.name AS role_name, a.principal_type, a.principal_id, a.scope_json,
       a.eligible, a.max_activation_hours, a.expires_at, a.reason, a.created_by, a.created_at,
       coalesce(u.display_name, g.name, s.display_name, '')::text AS principal_name, coalesce(i.login, '')::text AS principal_login,
       (a.principal_type IN ('entra_group', 'oidc_group') AND a.principal_type <> (SELECT company_group_type())
           OR a.principal_type = 'oidc_group' AND CASE (SELECT oidc_groups_source()) WHEN 'none' THEN true WHEN 'scim' THEN s.id IS NULL ELSE s.id IS NOT NULL END)::bool AS not_in_use
FROM role_assignments a
JOIN roles r ON r.id = a.role_id
LEFT JOIN users u ON a.principal_type = 'user' AND u.id::text = a.principal_id
LEFT JOIN groups g ON a.principal_type = 'iglu_group' AND g.id::text = a.principal_id
LEFT JOIN scim_groups s ON a.principal_type = 'oidc_group' AND s.id::text = a.principal_id
LEFT JOIN identities i ON i.user_id = u.id AND i.provider = (SELECT company_provider()) AND i.status = 'active'
ORDER BY a.created_at, a.id;

-- name: CreateAssignment :one
INSERT INTO role_assignments (role_id, principal_type, principal_id, scope_json, expires_at, reason, created_by, eligible, max_activation_hours)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
RETURNING id;

-- name: UserExists :one
SELECT EXISTS (SELECT 1 FROM users WHERE id = $1);

-- name: HoldsProviderGroup :one
-- Whether the person's account at the provider is in its group.
SELECT EXISTS (
    SELECT 1
    FROM identities i
    JOIN external_groups g ON g.provider = i.provider AND g.subject = i.subject
    WHERE i.user_id = @user_id AND i.provider = @provider AND g.group_id = @group_id
);

-- name: GetAssignment :one
SELECT role_id, principal_type, principal_id FROM role_assignments WHERE id = $1;

-- name: DeleteAssignment :exec
DELETE FROM role_assignments WHERE id = $1;

-- name: RoleHolders :many
-- The active people who can use one of the roles right now, for the whole
-- organisation or (with @any_scope) for any part of it, with the sign-in name
-- of their company account, as they would be without the assignment
-- @without (null: with every assignment). A person appears once per
-- assignment.
SELECT u.id, i.login, a.scope_json
FROM role_assignments a
JOIN users u ON u.status = 'active'
JOIN identities i ON i.user_id = u.id AND i.provider = (SELECT company_provider()) AND i.status = 'active'
WHERE a.role_id = ANY(@role_ids::uuid[]) AND a.id IS DISTINCT FROM @without::uuid
  AND NOT a.eligible
  AND (a.expires_at IS NULL OR a.expires_at > @at)
  AND (@any_scope::bool OR a.scope_json ->> 'type' = 'global')
  AND (
    (a.principal_type = 'user' AND a.principal_id = u.id::text)
    OR (a.principal_type = (SELECT company_group_type()) AND EXISTS (
        SELECT 1 FROM external_groups g
        WHERE g.provider = i.provider AND g.subject = i.subject AND g.group_id = a.principal_id
    ))
    OR (a.principal_type = 'iglu_group' AND a.principal_id IN (SELECT g::text FROM role_groups_of(u.id) AS g))
  );

-- name: FindPeople :many
-- Active people with an active company account whose name or sign-in name
-- contains @query, whatever its case. position() and not LIKE, so nothing in
-- the query is a wildcard.
-- shortcut: reads every user; move to a trigram index past some 50,000 users.
SELECT u.id, u.display_name, i.login
FROM users u
JOIN identities i ON i.user_id = u.id AND i.provider = (SELECT company_provider()) AND i.status = 'active'
WHERE u.status = 'active'
  AND (position(lower(@query::text) in lower(u.display_name)) > 0 OR position(lower(@query::text) in lower(i.login)) > 0)
ORDER BY u.display_name, u.id
LIMIT 20;

-- name: EligibleForUser :many
-- The eligible assignments an active user can activate right now: their own,
-- and those of groups their active company account holds, each with
-- the end of this person's running activation, if there is one.
SELECT a.id, a.role_id, r.name AS role_name, a.scope_json, a.max_activation_hours, a.expires_at,
       (SELECT max(x.expires_at) FROM role_activations x
        WHERE x.assignment_id = a.id AND x.user_id = u.id AND x.activated_at <= @at AND x.expires_at > @at)::timestamptz AS active_until
FROM role_assignments a
JOIN roles r ON r.id = a.role_id
JOIN users u ON u.id = @user_id AND u.status = 'active'
WHERE a.eligible
  AND (a.expires_at IS NULL OR a.expires_at > @at)
  AND (
    (a.principal_type = 'user' AND a.principal_id = u.id::text)
    OR (a.principal_type = (SELECT company_group_type()) AND EXISTS (
        SELECT 1
        FROM identities i
        JOIN external_groups g ON g.provider = i.provider AND g.subject = i.subject
        WHERE i.user_id = u.id AND i.provider = (SELECT company_provider()) AND i.status = 'active'
          AND g.group_id = a.principal_id
    ))
    OR (a.principal_type = 'iglu_group' AND a.principal_id IN (SELECT g::text FROM role_groups_of(u.id) AS g))
  )
ORDER BY r.name, a.created_at, a.id;

-- name: CreateActivation :exec
INSERT INTO role_activations (assignment_id, user_id, reason, activated_at, expires_at)
VALUES ($1, $2, $3, $4, $5);

-- name: ListRoleHolders :many
-- Every way an active person with an active company account holds a role
-- that has not ended, by the person's name: their own assignments and those
-- of groups the account is in. An eligible one comes with the end of
-- the person's running activation, if there is one.
-- shortcut: no paging; a firm has tens of admins. Page it past some 5,000 rows.
SELECT u.id AS user_id, u.display_name, i.login, a.id, a.role_id, a.principal_type, a.principal_id,
       a.scope_json, a.expires_at, a.eligible,
       ARRAY(SELECT p.provider FROM identities p WHERE p.user_id = u.id AND p.status = 'active' ORDER BY p.provider)::text[] AS providers,
       (SELECT max(x.expires_at) FROM role_activations x
        WHERE x.assignment_id = a.id AND x.user_id = u.id AND x.activated_at <= @at AND x.expires_at > @at)::timestamptz AS active_until
FROM role_assignments a
JOIN users u ON u.status = 'active'
JOIN identities i ON i.user_id = u.id AND i.provider = (SELECT company_provider()) AND i.status = 'active'
WHERE (a.expires_at IS NULL OR a.expires_at > @at)
  AND (
    (a.principal_type = 'user' AND a.principal_id = u.id::text)
    OR (a.principal_type = (SELECT company_group_type()) AND EXISTS (
        SELECT 1 FROM external_groups g
        WHERE g.provider = i.provider AND g.subject = i.subject AND g.group_id = a.principal_id
    ))
    OR (a.principal_type = 'iglu_group' AND a.principal_id IN (SELECT g::text FROM role_groups_of(u.id) AS g))
  )
ORDER BY u.display_name, u.id, a.created_at, a.id;

-- name: ListPeopleOnEmergencyList :many
-- The active people whose active company account is on the emergency admin
-- list, by the names EmergencyName gives.
SELECT u.id, u.display_name, i.login,
       ARRAY(SELECT p.provider FROM identities p WHERE p.user_id = u.id AND p.status = 'active' ORDER BY p.provider)::text[] AS providers
FROM users u
JOIN identities i ON i.user_id = u.id AND i.provider = (SELECT company_provider()) AND i.status = 'active'
WHERE u.status = 'active' AND (CASE WHEN i.provider = 'oidc' THEN 'oidc:' || substr(i.subject, length(i.issuer) + 2) ELSE lower(i.login) END) = ANY(@names::text[])
ORDER BY u.display_name, u.id;

-- name: PersonForAccess :one
-- What an access check needs to know about a person.
SELECT u.status, coalesce(u.suspended_reason, '')::text AS suspended_reason, coalesce(u.cost_centre, '')::text AS cost_centre,
       EXISTS (SELECT 1 FROM identities i WHERE i.user_id = u.id AND i.provider = (SELECT company_provider()) AND i.status = 'active') AS company
FROM users u WHERE u.id = $1;

-- name: IgluGroupForRoles :one
-- An Iglu group a role could be given to, and whether the giver counts in it.
SELECT g.is_builtin, g.name, (g.id IN (SELECT role_groups_of(@giver::uuid)))::bool AS giver_in
FROM groups g WHERE g.id = @id;

-- name: RolesGivenToGroupsOrAbove :many
-- The roles given to these Iglu groups or to a group above one of them: what
-- someone who starts counting in them would get.
WITH RECURSIVE up(id) AS (
    SELECT unnest(sqlc.arg(groups)::uuid[])
    UNION
    SELECT p.parent_group_id FROM up JOIN group_parents p ON p.group_id = up.id
)
SELECT a.role_id, a.scope_json
FROM role_assignments a
WHERE a.principal_type = 'iglu_group' AND a.principal_id IN (SELECT up.id::text FROM up)
  AND (a.expires_at IS NULL OR a.expires_at > sqlc.arg(at))
ORDER BY a.created_at, a.id;

-- name: MemberGroupsOf :many
SELECT g::text AS id FROM member_groups_of(sqlc.arg(person)::uuid) AS g ORDER BY 1;

-- name: GroupsAbove :many
-- Every group above these, not these themselves.
WITH RECURSIVE up(id) AS (
    SELECT p.parent_group_id FROM group_parents p WHERE p.group_id = ANY(sqlc.arg(groups)::uuid[])
    UNION
    SELECT p.parent_group_id FROM up JOIN group_parents p ON p.group_id = up.id
)
SELECT id::text FROM up ORDER BY 1;

-- name: GroupsBelow :many
-- These groups and every group below them.
WITH RECURSIVE down(id) AS (
    SELECT g.id FROM groups g WHERE g.id = ANY(sqlc.arg(groups)::uuid[])
    UNION
    SELECT p.group_id FROM down JOIN group_parents p ON p.parent_group_id = down.id
)
SELECT id::text FROM down ORDER BY 1;

-- name: GroupsForScope :many
SELECT id::text, is_builtin FROM groups WHERE id = ANY(sqlc.arg(groups)::uuid[]);

-- name: PrincipalGroupName :one
-- The name of the group a role was given to: an Iglu group's, or what the
-- provider calls its own over SCIM or did at someone's sign-in.
SELECT coalesce(
    (SELECT g.name FROM groups g WHERE @kind::text = 'iglu_group' AND g.id::text = @id::text),
    (SELECT s.display_name FROM scim_groups s WHERE @kind::text = 'oidc_group' AND s.id::text = @id::text),
    (SELECT e.name FROM external_groups e WHERE e.provider = CASE @kind::text WHEN 'entra_group' THEN 'microsoft' WHEN 'oidc_group' THEN 'oidc' END
        AND e.group_id = @id::text AND e.name <> '' ORDER BY e.name LIMIT 1),
    '')::text;

-- name: CompanyGroupLinks :many
-- The links of Iglu groups to groups of the company sign-in.
SELECT g.name AS group_name, l.provider, l.group_ref, coalesce(s.display_name, l.display_name) AS display_name
FROM group_external_links l JOIN groups g ON g.id = l.group_id
LEFT JOIN scim_groups s ON l.provider = 'oidc' AND s.id::text = l.group_ref
WHERE l.provider = (SELECT company_provider())
ORDER BY g.name, l.group_ref;

-- name: PeopleWithoutCompanyAccount :many
-- The active people who have no account at the company sign-in, by name.
SELECT u.display_name FROM users u
WHERE u.status = 'active'
  AND NOT EXISTS (SELECT 1 FROM break_glass b WHERE b.user_id = u.id)
  AND NOT EXISTS (SELECT 1 FROM identities i WHERE i.user_id = u.id AND i.provider = (SELECT company_provider()) AND i.status = 'active')
ORDER BY u.display_name, u.id;

-- name: EndCompanySessions :execrows
-- The sessions of some people at the providers that can be the company sign-in.
DELETE FROM sessions WHERE user_id = ANY(@user_ids::uuid[]) AND auth_provider IN ('microsoft', 'oidc');
