-- name: UpsertBuiltinGroup :one
-- Writes a built-in group from code. Returns no row when a custom group
-- already has the name.
INSERT INTO groups (name, description, is_builtin)
VALUES ($1, $2, true)
ON CONFLICT (lower(name)) DO UPDATE SET name = EXCLUDED.name, description = EXCLUDED.description
WHERE groups.is_builtin
RETURNING id;

-- name: ListGroups :many
SELECT id, name, description, is_builtin, cost_centre, version, default_persona, welcome_message, onboarding_tutorials, tour_mandatory FROM groups;

-- name: ListGroupParents :many
SELECT group_id, parent_group_id FROM group_parents;

-- name: ListGroupOwners :many
SELECT o.group_id, o.user_id, u.display_name
FROM group_owners o JOIN users u ON u.id = o.user_id;

-- name: CountUsersIn :one
SELECT count(*) FROM users WHERE id = ANY(@ids::uuid[]);

-- name: CreateGroup :one
INSERT INTO groups (name, description, cost_centre, default_persona, welcome_message, onboarding_tutorials, tour_mandatory)
VALUES (@name, @description, @cost_centre, sqlc.narg(default_persona), @welcome_message, @onboarding_tutorials::text[], @tour_mandatory) RETURNING id;

-- name: UpdateGroup :exec
UPDATE groups SET name = @name, description = @description, cost_centre = @cost_centre, default_persona = sqlc.narg(default_persona),
    welcome_message = @welcome_message, onboarding_tutorials = @onboarding_tutorials::text[], tour_mandatory = @tour_mandatory, version = version + 1
WHERE id = @id;

-- name: CountRolesGivenToGroup :one
SELECT count(*) FROM role_assignments WHERE principal_type = 'iglu_group' AND principal_id = sqlc.arg(id)::uuid::text;

-- name: CountDataSourcesSidedWithGroup :one
-- Data sources whose barrier side is the group (spec §5.9): the side is kept as
-- text, so no foreign key guards it.
SELECT count(*) FROM data_sources WHERE barrier_side = sqlc.arg(id)::uuid::text;

-- name: DeleteGroup :exec
DELETE FROM groups WHERE id = $1;

-- name: DeleteGroupOwners :exec
DELETE FROM group_owners WHERE group_id = $1;

-- name: AddGroupOwners :exec
INSERT INTO group_owners (group_id, user_id) SELECT @group_id, unnest(@users::uuid[]);

-- name: DeleteGroupParents :exec
DELETE FROM group_parents WHERE group_id = $1;

-- name: AddGroupParents :exec
INSERT INTO group_parents (group_id, parent_group_id) SELECT @group_id, unnest(@parents::uuid[]);

-- name: UpsertGroupMembers :exec
-- Adding someone again replaces when their membership ends.
INSERT INTO group_members (group_id, user_id, expires_at, added_by)
SELECT @group_id, unnest(@users::uuid[]), @expires_at, @added_by
ON CONFLICT (group_id, user_id) DO UPDATE
SET expires_at = EXCLUDED.expires_at, added_by = EXCLUDED.added_by, added_at = now();

-- name: DeleteGroupMember :execrows
DELETE FROM group_members WHERE group_id = $1 AND user_id = $2;

-- name: ListDirectMembers :many
-- The people added by hand to any of the groups, whose membership has not ended.
SELECT m.group_id, m.user_id, u.display_name, m.expires_at, coalesce(a.display_name, '') AS added_by
FROM group_members m
JOIN users u ON u.id = m.user_id
LEFT JOIN users a ON a.id = m.added_by
WHERE m.group_id = ANY(@groups::uuid[]) AND (m.expires_at IS NULL OR m.expires_at > now());

-- name: ListLinkedMembers :many
-- The people who hold a provider group that any of the groups is linked to,
-- by an account that is switched on.
SELECT l.group_id, l.provider, l.group_ref, coalesce(s.display_name, l.display_name) AS link_name, u.id AS user_id, u.display_name
FROM group_external_links l
LEFT JOIN scim_groups s ON l.provider = 'oidc' AND s.id::text = l.group_ref
JOIN external_groups e ON e.provider = l.provider AND e.group_id = l.group_ref
JOIN identities i ON i.provider = e.provider AND i.subject = e.subject AND i.status = 'active'
JOIN users u ON u.id = i.user_id
WHERE l.group_id = ANY(@groups::uuid[]);

-- name: GroupsHeldBy :many
-- The groups a person belongs to themselves: added by hand and not ended,
-- or through a link.
SELECT m.group_id FROM group_members m
WHERE m.user_id = @user_id AND (m.expires_at IS NULL OR m.expires_at > now())
UNION
SELECT l.group_id
FROM group_external_links l
JOIN external_groups e ON e.provider = l.provider AND e.group_id = l.group_ref
JOIN identities i ON i.provider = e.provider AND i.subject = e.subject AND i.status = 'active'
WHERE i.user_id = @user_id;

-- name: UpsertGroupLink :exec
INSERT INTO group_external_links (group_id, provider, group_ref, display_name) VALUES ($1, $2, $3, $4)
ON CONFLICT (group_id, provider, group_ref) DO UPDATE SET display_name = EXCLUDED.display_name;

-- name: DeleteGroupLink :execrows
DELETE FROM group_external_links WHERE group_id = $1 AND provider = $2 AND group_ref = $3;

-- name: ListGroupLinks :many
-- A group of the SCIM directory goes by the name it has there now.
SELECT l.provider, l.group_ref, coalesce(s.display_name, l.display_name) AS display_name
FROM group_external_links l
LEFT JOIN scim_groups s ON l.provider = 'oidc' AND s.id::text = l.group_ref
WHERE l.group_id = $1
ORDER BY l.provider, l.group_ref;

-- name: ListUserNames :many
SELECT id, display_name FROM users;

-- name: FindUsersByNames :many
-- The people whose email, or whose login at any sign-in provider, is one of
-- the names. The names are lower case. An account that was merged into
-- another finds the one that was kept.
SELECT DISTINCT n.name::text AS name, u.id, u.display_name, u.status
FROM unnest(@names::text[]) AS n(name)
JOIN users w ON lower(w.email) = n.name
    OR EXISTS (SELECT 1 FROM identities i WHERE i.user_id = w.id AND lower(i.login) = n.name)
JOIN users u ON u.id = coalesce(w.merged_into, w.id);

-- name: HoldersOfExternalGroup :many
SELECT DISTINCT i.user_id
FROM external_groups e
JOIN identities i ON i.provider = e.provider AND i.subject = e.subject AND i.status = 'active'
WHERE e.provider = @provider AND e.group_id = @group_id;
