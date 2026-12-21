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
-- The sides of every barrier in force, for checking two people. Block
-- barriers come first: one of them stops the pair whatever is crossed.
SELECT b.id AS barrier_id, b.name, b.mode, s.side, s.group_id
FROM barriers b JOIN barrier_sides s ON s.barrier_id = b.id
WHERE b.enabled
ORDER BY b.mode <> 'block', b.id;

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

-- name: ActiveCrossing :one
-- Whether an approved crossing of the barrier between the two people is in
-- force, whichever of them asked for it.
SELECT EXISTS (
  SELECT 1 FROM barrier_crossings c
  WHERE c.barrier_id = @barrier_id AND c.status = 'approved' AND c.expires_at > now()
    AND c.counterpart_json->>'type' = 'user'
    AND ((c.user_id::text = @a::text AND c.counterpart_json->>'id' = @b::text)
      OR (c.user_id::text = @b::text AND c.counterpart_json->>'id' = @a::text))
);

-- name: InsertBarrierEvent :exec
INSERT INTO barrier_events (barrier_id, actor_id, other_id, purpose) VALUES (@barrier_id, @actor_id, @other_id, @purpose);

-- name: BarrierCrossings :many
-- Crossings, newest first: all of them, or those one person is in.
SELECT c.id, c.barrier_id, b.name AS barrier_name, c.user_id, u.display_name AS user_name,
    c.counterpart_json, coalesce(o.display_name, '')::text AS counterpart_name,
    c.reason, c.status, c.days, c.created_at, c.approved_by, coalesce(a.display_name, '')::text AS approved_by_name,
    c.decided_at, c.decision_note, c.expires_at
FROM barrier_crossings c
JOIN barriers b ON b.id = c.barrier_id
JOIN users u ON u.id = c.user_id
LEFT JOIN users o ON o.id::text = c.counterpart_json->>'id'
LEFT JOIN users a ON a.id = c.approved_by
WHERE (sqlc.narg(person)::uuid IS NULL OR c.user_id = sqlc.narg(person)::uuid OR c.counterpart_json->>'id' = sqlc.narg(person)::uuid::text)
  AND (sqlc.narg(id)::uuid IS NULL OR c.id = sqlc.narg(id)::uuid)
ORDER BY c.created_at DESC
LIMIT 500;

-- name: OpenCrossing :one
-- Whether the two already have a crossing of the barrier waiting or in force.
SELECT EXISTS (
  SELECT 1 FROM barrier_crossings c
  WHERE c.barrier_id = @barrier_id AND (c.status = 'pending' OR (c.status = 'approved' AND c.expires_at > now()))
    AND c.counterpart_json->>'type' = 'user'
    AND ((c.user_id::text = @a::text AND c.counterpart_json->>'id' = @b::text)
      OR (c.user_id::text = @b::text AND c.counterpart_json->>'id' = @a::text))
);

-- name: InsertBarrierCrossing :one
INSERT INTO barrier_crossings (barrier_id, user_id, counterpart_json, reason, days)
VALUES (@barrier_id, @user_id, @counterpart_json, @reason, @days)
RETURNING id;

-- name: DecideBarrierCrossing :execrows
-- Approves or rejects a crossing still waiting; an approval runs for its days from now.
UPDATE barrier_crossings SET status = @status, approved_by = @decided_by, decided_at = now(), decision_note = @note,
    expires_at = CASE WHEN @status::text = 'approved' THEN now() + make_interval(days => days) END
WHERE id = @id AND status = 'pending';

-- name: RevokeBarrierCrossing :execrows
-- Ends a crossing waiting or in force.
UPDATE barrier_crossings SET status = 'revoked', decision_note = @note, expires_at = least(coalesce(expires_at, now()), now())
WHERE id = @id AND (status = 'pending' OR (status = 'approved' AND expires_at > now()));

-- name: BarrierEvents :many
-- Stopped attempts since a time, newest first.
SELECT e.id, e.barrier_id, coalesce(b.name, '')::text AS barrier_name, e.actor_id, coalesce(a.display_name, '')::text AS actor_name,
    e.other_id, coalesce(o.display_name, '')::text AS other_name, e.purpose, e.created_at
FROM barrier_events e
LEFT JOIN barriers b ON b.id = e.barrier_id
LEFT JOIN users a ON a.id = e.actor_id
LEFT JOIN users o ON o.id = e.other_id
WHERE e.created_at >= @since AND (sqlc.narg(barrier)::uuid IS NULL OR e.barrier_id = sqlc.narg(barrier)::uuid)
ORDER BY e.created_at DESC, e.id DESC
LIMIT 500;

-- name: CountBarrierEventsBy :one
-- How many attempts of one person barriers stopped since a time.
SELECT count(*) FROM barrier_events WHERE actor_id = @actor_id AND created_at >= @since;
