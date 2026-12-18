-- name: InsertBuiltinPolicy :one
-- Writes a built-in policy from code the first time. Returns no row when it
-- is already there, or when a custom policy has the name (told apart by the
-- caller).
INSERT INTO policies (name, description, kind, fields, is_builtin)
VALUES ($1, $2, $3, $4, true)
ON CONFLICT (lower(name)) DO NOTHING
RETURNING id;

-- name: GetPolicyByName :one
SELECT id, is_builtin FROM policies WHERE lower(name) = lower(@name::text);

-- name: AttachPolicy :exec
INSERT INTO group_policies (group_id, policy_id) VALUES ($1, $2) ON CONFLICT DO NOTHING;

-- name: ListPolicies :many
SELECT p.id, p.name, p.description, p.kind, p.fields, p.is_builtin, p.version, p.updated_at,
       (SELECT count(*) FROM group_policies g WHERE g.policy_id = p.id)::int AS attached
FROM policies p;

-- name: CreatePolicy :one
INSERT INTO policies (name, description, kind, fields) VALUES ($1, $2, $3, $4) RETURNING id;

-- name: UpdatePolicy :execrows
-- Changes a custom policy if it is still at the version the caller read.
UPDATE policies SET name = $2, description = $3, kind = $4, fields = $5,
    version = version + 1, updated_at = now()
WHERE id = $1 AND version = @read_version AND NOT is_builtin;

-- name: DeletePolicy :execrows
DELETE FROM policies WHERE id = $1 AND NOT is_builtin
AND NOT EXISTS (SELECT 1 FROM group_policies WHERE policy_id = $1);

-- name: GetBuiltinGroupID :one
SELECT id FROM groups WHERE is_builtin AND name = $1;

-- name: DetachPolicy :execrows
DELETE FROM group_policies WHERE group_id = $1 AND policy_id = $2;

-- name: PolicyIDsOfGroup :many
SELECT policy_id FROM group_policies WHERE group_id = $1;

-- name: GroupExists :one
SELECT EXISTS (SELECT 1 FROM groups WHERE id = $1);
