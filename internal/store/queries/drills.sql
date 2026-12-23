-- name: StartDrill :one
-- Begins a restore drill (spec §15.3); no row while one is unfinished.
INSERT INTO restore_drills (scheduled, requested_by) VALUES (@scheduled, @requested_by)
ON CONFLICT ((true)) WHERE finished_at IS NULL DO NOTHING
RETURNING *;

-- name: OpenDrill :one
SELECT * FROM restore_drills WHERE finished_at IS NULL;

-- name: LastScheduledDrill :one
SELECT max(at)::timestamptz AS at FROM restore_drills WHERE scheduled HAVING count(*) > 0;

-- name: AddDrillSample :one
-- The drill's next backup to restore. node is where it was found; the restore
-- goes there when nothing says otherwise.
INSERT INTO restore_drill_samples (drill_id, position, igloo_id, igloo_name, backup, backup_at, node)
VALUES (@drill_id, @position, @igloo_id, @igloo_name, @backup, @backup_at, @node)
RETURNING *;

-- name: ResumeDrillSample :one
-- The restore that a server which stopped left unfinished, to begin again.
UPDATE restore_drill_samples SET tries = tries + 1, started_at = now()
WHERE drill_id = @drill_id AND result = ''
RETURNING *;

-- name: DropDrillSample :exec
-- Its backup went away before it was restored, so it says nothing.
DELETE FROM restore_drill_samples WHERE id = @id;

-- name: DrillSample :one
SELECT * FROM restore_drill_samples WHERE id = @id;

-- name: DrillContainers :many
-- What drills have on the cluster: one run at a time works on it, so at the
-- start of a run it is what an earlier one left.
SELECT * FROM restore_drill_samples WHERE vmid IS NOT NULL ORDER BY started_at;

-- name: HoldDrillVMID :execrows
UPDATE restore_drill_samples SET vmid = @vmid::int, node = @node WHERE id = @id AND vmid IS NULL;

-- name: SetDrillAddress :execrows
UPDATE restore_drill_samples SET ip = @ip, mac = @mac WHERE id = @id AND ip IS NULL;

-- name: DrillBooted :exec
UPDATE restore_drill_samples SET booted_at = now() WHERE id = @id;

-- name: DrillEnrolCandidate :one
-- The restored igloo that may enrol from an address and MAC, and whether the key
-- is that of the template build it names: a backup can be older than the version
-- its igloo is on now. Locked, so one enrolment wins.
SELECT s.id, s.booted_at,
       EXISTS (SELECT 1 FROM templates t WHERE t.build_id = @build_id::text AND t.enrol_key_hash = @key_hash::bytea) AS key_ok
FROM restore_drill_samples s
WHERE s.ip = @ip AND s.mac = @mac AND s.result = '' AND s.booted_at IS NOT NULL AND s.control_sealed IS NULL
FOR UPDATE OF s;

-- name: EnrolDrill :exec
UPDATE restore_drill_samples SET cert_fingerprint = @cert_fingerprint, control_sealed = @control_sealed WHERE id = @id;

-- name: FinishDrillSample :exec
-- Keeps when it was finished first: a container that then cannot be removed
-- fails it later.
UPDATE restore_drill_samples SET result = @result, detail = @detail, finished_at = coalesce(finished_at, now()) WHERE id = @id;

-- name: ReleaseDrillIP :exec
UPDATE ip_allocations SET released_at = now() WHERE ip = @ip AND igloo_id IS NULL AND released_at IS NULL;

-- name: ForgetDrillContainer :exec
UPDATE restore_drill_samples SET vmid = NULL, ip = NULL, mac = NULL, booted_at = NULL, cert_fingerprint = '', control_sealed = NULL WHERE id = @id;

-- name: FinishDrill :one
-- A drill passes when every backup it restored did.
UPDATE restore_drills d SET finished_at = now(), detail = @detail,
    result = CASE WHEN @detail <> '' OR EXISTS (SELECT 1 FROM restore_drill_samples s WHERE s.drill_id = d.id AND s.result <> 'passed') THEN 'failed' ELSE 'passed' END
WHERE d.id = @id
RETURNING *;

-- name: ForgetDrills :exec
-- Old drills go, but never the last one.
DELETE FROM restore_drills o WHERE o.finished_at < @before AND o.at < (SELECT max(l.at) FROM restore_drills l WHERE l.finished_at IS NOT NULL);

-- name: LatestDrills :many
SELECT sqlc.embed(d), coalesce(u.display_name, '')::text AS requested_by_name
FROM restore_drills d LEFT JOIN users u ON u.id = d.requested_by
ORDER BY d.at DESC LIMIT @most;

-- name: DrillSamples :many
SELECT * FROM restore_drill_samples WHERE drill_id = ANY(@drills::uuid[]) ORDER BY drill_id, position;

-- name: LastDrill :one
SELECT * FROM restore_drills WHERE finished_at IS NOT NULL ORDER BY at DESC LIMIT 1;

-- name: FailedDrill :one
-- The last finished drill, if it failed, for an anomaly rule (spec §17.2).
SELECT d.id, d.finished_at, d.detail, (SELECT count(*) FROM restore_drill_samples s WHERE s.drill_id = d.id)::int AS tried,
       (SELECT count(*) FROM restore_drill_samples s WHERE s.drill_id = d.id AND s.result = 'failed')::int AS failed
FROM restore_drills d WHERE d.id = (SELECT l.id FROM restore_drills l WHERE l.finished_at IS NOT NULL ORDER BY l.at DESC LIMIT 1) AND d.result = 'failed';
