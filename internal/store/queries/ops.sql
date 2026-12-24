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

-- name: StopCandidates :many
-- Igloos with a container that an emergency stop could reach (spec §15.1).
-- An igloo of a team template also counts to the official one below it.
SELECT i.id, i.name, i.owner_id, i.template_id, coalesce(t.based_on_template_id, '')::text AS based_on, i.vmid, i.status
FROM igloos i LEFT JOIN templates t ON t.id = i.template_id AND t.version = i.template_version
WHERE i.vmid IS NOT NULL AND i.status NOT IN ('queued', 'creating', 'deleting', 'archived')
ORDER BY i.id;

-- name: InsertStop :one
INSERT INTO ops_stops (scope, targets, mode, reason, created_by, server_id)
VALUES (@scope, @targets, @mode, @reason, sqlc.narg(created_by), sqlc.narg(server_id))
RETURNING id, created_at;

-- name: InsertStopItem :exec
INSERT INTO ops_stop_items (stop_id, igloo_id) VALUES (@stop_id, @igloo_id);

-- name: FinishStopItem :exec
UPDATE ops_stop_items SET status = @status, error = @error, finished_at = now()
WHERE stop_id = @stop_id AND igloo_id = @igloo_id AND status = 'pending';

-- name: FinishStop :exec
UPDATE ops_stops SET finished_at = now() WHERE id = @id AND finished_at IS NULL;

-- name: LockCuttingStops :exec
-- One restore at a time, so that two stops holding the same igloo cannot each
-- leave it to the other.
SELECT id FROM ops_stops WHERE mode = 'network_cut' AND restored_at IS NULL ORDER BY id FOR UPDATE;

-- name: LetGoOfNetwork :exec
UPDATE ops_stops SET restored_at = coalesce(restored_at, now()) WHERE id = @id;

-- name: RestoreStopNetwork :many
-- Ends the network cut of the igloos a stop reached; the reconciler puts the
-- baseline back. It answers with every one that was cut: those that another
-- stop or a quarantine holds stay so.
WITH back AS (
    UPDATE igloos SET network_cut_at = NULL
    WHERE id IN (SELECT igloo_id FROM ops_stop_items WHERE stop_id = @stop_id)
      AND network_cut_at IS NOT NULL AND status <> 'quarantined' AND NOT cut_by_stop(id)
    RETURNING id
)
SELECT i.id, i.name, (i.status = 'quarantined')::boolean AS quarantined, EXISTS (SELECT 1 FROM back WHERE back.id = i.id)::boolean AS restored
FROM igloos i JOIN ops_stop_items o ON o.igloo_id = i.id
WHERE o.stop_id = @stop_id AND i.network_cut_at IS NOT NULL
ORDER BY i.name, i.id;

-- name: Stops :many
-- The newest emergency stops with their counts.
SELECT s.id, s.scope, s.targets, s.mode, s.reason, s.created_by, s.created_at, s.finished_at,
       count(*) FILTER (WHERE i.status = 'done')    AS done,
       count(*) FILTER (WHERE i.status = 'failed')  AS failed,
       count(*) FILTER (WHERE i.status = 'skipped') AS skipped,
       count(*) FILTER (WHERE i.status = 'pending') AS pending
FROM ops_stops s LEFT JOIN ops_stop_items i ON i.stop_id = s.id
WHERE sqlc.narg(id)::uuid IS NULL OR s.id = sqlc.narg(id)::uuid
GROUP BY s.id ORDER BY s.created_at DESC LIMIT 50;

-- name: StopItems :many
SELECT i.igloo_id, g.name, g.owner_id, i.status, i.error, i.finished_at
FROM ops_stop_items i JOIN igloos g ON g.id = i.igloo_id
WHERE i.stop_id = @stop_id
ORDER BY (i.status = 'pending'), i.finished_at DESC NULLS LAST, g.name;

-- name: PendingStopItems :many
-- The igloos a stop has still to reach, for its run or its resumption.
SELECT i.igloo_id FROM ops_stop_items i WHERE i.stop_id = @stop_id AND i.status = 'pending';

-- name: StalledStops :many
-- Unfinished stops whose server is gone (spec §15.1), or on which no igloo
-- has ended for a while. With @starting also those that name no server.
SELECT s.id, s.server_id FROM ops_stops s
WHERE s.finished_at IS NULL
  AND (s.server_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM server_instances v
                                               WHERE v.id = s.server_id AND v.seen_at >= now() - make_interval(secs => @lease_seconds::float8))
    OR s.server_id IS NULL AND @starting::boolean
    OR s.created_at < now() - make_interval(secs => @idle_seconds::float8)
       AND NOT EXISTS (SELECT 1 FROM ops_stop_items i
                       WHERE i.stop_id = s.id AND i.finished_at >= now() - make_interval(secs => @idle_seconds::float8)))
ORDER BY s.created_at;

-- name: TakeStop :execrows
-- Takes over a stop, unless another server did meanwhile.
UPDATE ops_stops SET server_id = sqlc.narg(server_id) WHERE id = @id AND finished_at IS NULL AND server_id IS NOT DISTINCT FROM sqlc.narg(was);

-- name: GroupNames :many
SELECT id::text, name FROM groups WHERE id = ANY(@ids::uuid[]);

-- name: TemplateNames :many
SELECT DISTINCT ON (id) id, name FROM templates WHERE id = ANY(@ids::text[]) ORDER BY id, version DESC;

-- name: UserNames :many
SELECT id::text, display_name AS name FROM users WHERE id = ANY(@ids::uuid[]);
