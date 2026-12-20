-- name: Barriers :many
SELECT b.*, coalesce(u.display_name, '')::text AS owner_name
FROM barriers b LEFT JOIN users u ON u.id = b.owner_id ORDER BY lower(b.name);

-- name: Barrier :one
SELECT b.*, coalesce(u.display_name, '')::text AS owner_name
FROM barriers b LEFT JOIN users u ON u.id = b.owner_id WHERE b.id = @id;

-- name: BarrierSides :many
-- The groups on each side of the barriers, by name.
SELECT s.barrier_id, s.side, s.group_id, g.name AS group_name
FROM barrier_sides s JOIN groups g ON g.id = s.group_id
WHERE s.barrier_id = ANY(@barriers::uuid[]) ORDER BY s.side, lower(g.name);

-- name: EnabledBarrierSides :many
-- The sides of every barrier in force, for checking two people.
SELECT b.id AS barrier_id, b.name, b.mode, s.side, s.group_id
FROM barriers b JOIN barrier_sides s ON s.barrier_id = b.id
WHERE b.enabled;

-- name: InsertBarrier :one
INSERT INTO barriers (name, description, mode, owner_id, enabled)
VALUES (@name, @description, @mode, @owner_id, @enabled)
RETURNING id;

-- name: UpdateBarrier :one
-- Changes a barrier only at the version the caller read.
UPDATE barriers SET name = @name, description = @description, mode = @mode, owner_id = @owner_id,
    enabled = @enabled, version = version + 1, updated_at = now()
WHERE id = @id AND version = @version
RETURNING id;

-- name: DeleteBarrierSides :exec
DELETE FROM barrier_sides WHERE barrier_id = @barrier_id;

-- name: InsertBarrierSides :exec
INSERT INTO barrier_sides (barrier_id, side, group_id)
SELECT @barrier_id, @side, unnest(@groups::uuid[]);
