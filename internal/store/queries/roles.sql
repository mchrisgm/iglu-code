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
-- those of Entra groups their active Microsoft account holds. A GitHub team
-- never matches (spec §4.1). Eligible assignments wait for activation.
SELECT a.id, a.role_id, a.principal_type, a.principal_id, a.scope_json
FROM role_assignments a
JOIN users u ON u.id = @user_id AND u.status = 'active'
WHERE NOT a.eligible
  AND (a.expires_at IS NULL OR a.expires_at > @at)
  AND (
    (a.principal_type = 'user' AND a.principal_id = u.id::text)
    OR (a.principal_type = 'entra_group' AND EXISTS (
        SELECT 1
        FROM identities i
        JOIN external_groups g ON g.provider = i.provider AND g.subject = i.subject
        WHERE i.user_id = u.id AND i.provider = 'microsoft' AND i.status = 'active'
          AND g.group_id = a.principal_id
    ))
  )
ORDER BY a.created_at, a.id;
