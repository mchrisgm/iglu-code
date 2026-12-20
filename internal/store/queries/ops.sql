-- name: OpenFreezes :many
-- Freezes not lifted: in force, or scheduled (spec §15.1).
SELECT id, scope, targets, message, eta, starts_at, reason, stop_id, created_by, created_at
FROM ops_freezes WHERE lifted_at IS NULL
ORDER BY starts_at, created_at;

-- name: InsertFreeze :one
INSERT INTO ops_freezes (scope, targets, message, eta, starts_at, reason, stop_id, created_by)
VALUES (@scope, @targets, @message, sqlc.narg(eta), @starts_at, @reason, sqlc.narg(stop_id), sqlc.narg(created_by))
RETURNING id, created_at;

-- name: LiftFreeze :execrows
UPDATE ops_freezes SET lifted_at = now(), lifted_by = sqlc.narg(lifted_by)
WHERE id = @id AND lifted_at IS NULL;

-- name: ExistingGroups :many
SELECT id::text FROM groups WHERE id = ANY(@ids::uuid[]);

-- name: ExistingTemplates :many
SELECT DISTINCT id FROM templates WHERE id = ANY(@ids::text[]);
