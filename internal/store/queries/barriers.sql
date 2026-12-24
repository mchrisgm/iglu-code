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

-- name: GroupsLinkedThrough :many
-- The Iglu groups a person is in through what their account of one provider
-- holds: the linked half of member_groups_of.
SELECT DISTINCT l.group_id FROM identities i
JOIN external_groups e ON e.provider = i.provider AND e.subject = i.subject
JOIN group_external_links l ON l.provider = e.provider AND l.group_ref = e.group_id
WHERE i.user_id = @user_id AND i.provider = @provider AND i.status = 'active';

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
-- force, whichever of them asked for it: one between them, or one of the
-- resources of one of them being reached (kind:id), which opens only that.
SELECT EXISTS (
  SELECT 1 FROM barrier_crossings c
  WHERE c.barrier_id = @barrier_id AND c.status = 'approved' AND c.expires_at > now()
    AND ((c.counterpart_json->>'type' = 'user'
        AND ((c.user_id::text = @a::text AND c.counterpart_json->>'id' = @b::text)
          OR (c.user_id::text = @b::text AND c.counterpart_json->>'id' = @a::text)))
      OR (c.counterpart_json->>'type' = 'resource' AND c.user_id::text IN (@a::text, @b::text)
        AND (c.counterpart_json->>'kind') || ':' || (c.counterpart_json->>'id') = ANY(@resources::text[])))
);

-- name: OpenedResources :many
-- The resources (kind:id) approved crossings in force open to a person.
SELECT ((c.counterpart_json->>'kind') || ':' || (c.counterpart_json->>'id'))::text AS resource
FROM barrier_crossings c
WHERE c.user_id = @user_id AND c.status = 'approved' AND c.expires_at > now() AND c.counterpart_json->>'type' = 'resource';

-- name: InsertBarrierEvent :exec
INSERT INTO barrier_events (barrier_id, actor_id, other_id, purpose) VALUES (@barrier_id, @actor_id, @other_id, @purpose);

-- name: BarrierCrossings :many
-- Crossings, those that wait for a decision first and then the newest: all
-- of them, or those one person is in, and at most so many. The counterpart of
-- a crossing to a resource is the resource's owner.
SELECT c.id, c.barrier_id, b.name AS barrier_name, c.user_id, u.display_name AS user_name,
    c.counterpart_json, coalesce(o.display_name, '')::text AS counterpart_name,
    coalesce(ig.name, si.name, pr.name, '')::text AS resource_name,
    c.reason, c.status, c.days, c.created_at, c.approved_by, coalesce(a.display_name, '')::text AS approved_by_name,
    c.decided_at, c.decision_note, c.expires_at
FROM barrier_crossings c
JOIN barriers b ON b.id = c.barrier_id
JOIN users u ON u.id = c.user_id
LEFT JOIN users o ON o.id::text = coalesce(c.counterpart_json->>'owner', c.counterpart_json->>'id')
LEFT JOIN igloos ig ON c.counterpart_json->>'kind' = 'igloo' AND ig.id::text = c.counterpart_json->>'id'
LEFT JOIN sites si ON c.counterpart_json->>'kind' = 'site' AND si.id::text = c.counterpart_json->>'id'
LEFT JOIN projects pr ON c.counterpart_json->>'kind' = 'project' AND pr.id::text = c.counterpart_json->>'id'
LEFT JOIN users a ON a.id = c.approved_by
WHERE (sqlc.narg(person)::uuid IS NULL OR c.user_id = sqlc.narg(person)::uuid
    OR coalesce(c.counterpart_json->>'owner', c.counterpart_json->>'id') = sqlc.narg(person)::uuid::text)
  AND (sqlc.narg(id)::uuid IS NULL OR c.id = sqlc.narg(id)::uuid)
ORDER BY c.status = 'pending' DESC, c.created_at DESC
LIMIT sqlc.narg(at_most)::int;

-- name: OpenCrossing :one
-- Whether the two already have a crossing of the barrier waiting or in
-- force: between them, or to the same resource when one is named (kind:id).
SELECT EXISTS (
  SELECT 1 FROM barrier_crossings c
  WHERE c.barrier_id = @barrier_id AND (c.status = 'pending' OR (c.status = 'approved' AND c.expires_at > now()))
    AND ((@resource::text = '' AND c.counterpart_json->>'type' = 'user'
        AND ((c.user_id::text = @a::text AND c.counterpart_json->>'id' = @b::text)
          OR (c.user_id::text = @b::text AND c.counterpart_json->>'id' = @a::text)))
      OR (c.counterpart_json->>'type' = 'resource' AND c.user_id::text = @a::text
        AND (c.counterpart_json->>'kind') || ':' || (c.counterpart_json->>'id') = @resource::text))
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

-- name: SitesSharedBy :many
-- The hosted sites these people share with anyone.
SELECT id, name, owner_id, exposure, audience_json FROM sites
WHERE ended_at IS NULL AND exposure <> 'private' AND owner_id = ANY(@owners::uuid[]) ORDER BY id;

-- name: ProjectsSharedBy :many
-- The projects these people own, with their collaborators.
SELECT p.id, p.name, p.owner_id, array_agg(m.user_id)::uuid[] AS members
FROM projects p JOIN project_members m ON m.project_id = p.id
WHERE p.archived_at IS NULL AND p.owner_id = ANY(@owners::uuid[]) GROUP BY p.id ORDER BY p.id;

-- name: SidedDataSources :many
-- The data sources on a side of a barrier, with everyone who holds a grant
-- in force or has the source attached to an igloo.
SELECT s.id, s.name, s.barrier_side, s.owner_user_ids, ARRAY(
    SELECT g.user_id FROM data_access_grants g WHERE g.source_id = s.id AND g.revoked_at IS NULL AND g.expires_at > now()
    UNION
    SELECT i.owner_id FROM data_attachments a JOIN igloos i ON i.id = a.igloo_id WHERE a.source_id = s.id
  )::uuid[] AS people
FROM data_sources s WHERE s.barrier_side <> '' ORDER BY s.id;

-- name: CrossingsInForce :many
SELECT user_id, counterpart_json FROM barrier_crossings WHERE barrier_id = @barrier_id AND status = 'approved' AND expires_at > now();

-- name: LockBarrier :one
-- Holds a barrier while what it suspends is worked out, so two scans at
-- once do not both report the same.
SELECT enabled FROM barriers WHERE id = @id FOR UPDATE;

-- name: BarrierSuspensions :many
-- What a barrier suspends, newest first, with the names of the people.
SELECT s.kind, s.object_id, s.name, s.owners, s.people, s.found_at,
    ARRAY(SELECT u.display_name FROM users u WHERE u.id = ANY(s.owners) ORDER BY lower(u.display_name))::text[] AS owner_names,
    ARRAY(SELECT u.display_name FROM users u WHERE u.id = ANY(s.people) ORDER BY lower(u.display_name))::text[] AS people_names
FROM barrier_suspensions s WHERE s.barrier_id = @barrier_id ORDER BY s.found_at DESC, lower(s.name), s.object_id;

-- name: PutBarrierSuspension :exec
INSERT INTO barrier_suspensions (barrier_id, kind, object_id, name, owners, people)
VALUES (@barrier_id, @kind, @object_id, @name, @owners, @people)
ON CONFLICT (barrier_id, kind, object_id) DO UPDATE SET name = excluded.name, owners = excluded.owners, people = excluded.people;

-- name: DeleteBarrierSuspensions :exec
-- Drops what no longer crosses the barrier; keep holds kind:id.
DELETE FROM barrier_suspensions WHERE barrier_id = @barrier_id AND NOT (kind || ':' || object_id::text = ANY(@keep::text[]));
