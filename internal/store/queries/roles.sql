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
