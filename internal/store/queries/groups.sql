-- name: UpsertBuiltinGroup :one
-- Writes a built-in group from code. Returns no row when a custom group
-- already has the name.
INSERT INTO groups (name, description, is_builtin)
VALUES ($1, $2, true)
ON CONFLICT (lower(name)) DO UPDATE SET name = EXCLUDED.name, description = EXCLUDED.description
WHERE groups.is_builtin
RETURNING id;

-- name: ListGroups :many
SELECT id, name, description, is_builtin, cost_centre, version FROM groups;

-- name: ListGroupParents :many
SELECT group_id, parent_group_id FROM group_parents;

-- name: ListGroupOwners :many
SELECT o.group_id, o.user_id, u.display_name
FROM group_owners o JOIN users u ON u.id = o.user_id;

-- name: CountUsersIn :one
SELECT count(*) FROM users WHERE id = ANY(@ids::uuid[]);

-- name: CreateGroup :one
INSERT INTO groups (name, description, cost_centre) VALUES ($1, $2, $3) RETURNING id;

-- name: UpdateGroup :exec
UPDATE groups SET name = $2, description = $3, cost_centre = $4, version = version + 1 WHERE id = $1;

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
