-- name: UpsertCapacityNode :exec
-- A node's size as the capacity sampler read it (spec §12.9), its storages
-- and, when online, that it was seen (spec §15.3).
INSERT INTO capacity_nodes (node, online, cores, memory_mb, storage_gb, storage_used_gb, sampled_at, storage_ids,
    shared_storage_ids, template_vmids, last_seen)
VALUES (@node, @online, @cores, @memory_mb, @storage_gb, @storage_used_gb, @sampled_at, @storage_ids::text[],
    @shared_storage_ids::text[], @template_vmids::int[], CASE WHEN @online::boolean THEN @sampled_at::timestamptz END)
ON CONFLICT (node) DO UPDATE SET online = excluded.online, cores = excluded.cores, memory_mb = excluded.memory_mb,
    storage_gb = excluded.storage_gb, storage_used_gb = excluded.storage_used_gb, sampled_at = excluded.sampled_at,
    storage_ids = excluded.storage_ids, shared_storage_ids = excluded.shared_storage_ids,
    template_vmids = excluded.template_vmids, last_seen = coalesce(excluded.last_seen, capacity_nodes.last_seen);

-- name: DeleteCapacityNodesBefore :exec
-- Nodes the cluster no longer lists.
DELETE FROM capacity_nodes WHERE sampled_at < @before;

-- name: CapacityNodes :many
SELECT * FROM capacity_nodes ORDER BY node;

-- name: LockCapacityNodes :many
-- The online nodes, locked for an admission check (spec §12.9 "No races").
SELECT * FROM capacity_nodes WHERE online ORDER BY node FOR UPDATE;

-- name: ClusterCommitment :one
-- What igloos have taken across the cluster: cores and memory of running
-- igloos (or on their way to running), disk of every igloo that has one with
-- its save points, as for team quotas (D-605).
WITH counted AS (
    SELECT status, status NOT IN ('waiting', 'stopped', 'saved', 'archived', 'error', 'deleting', 'quarantined') AS running,
           coalesce((settings_json->>'igloos.cores')::int, 0) AS cores,
           coalesce((settings_json->>'igloos.memory_mb')::int, 0) AS memory_mb,
           coalesce((settings_json->>'igloos.disk_gb')::int, 0) + ceil(save_points_bytes / 1073741824.0)::int AS disk_gb
    FROM igloos
)
SELECT coalesce(sum(cores) FILTER (WHERE running), 0)::int AS cores,
       coalesce(sum(memory_mb::bigint) FILTER (WHERE running), 0)::bigint AS memory_mb,
       coalesce(sum(disk_gb::bigint) FILTER (WHERE status NOT IN ('waiting', 'archived', 'deleting')), 0)::bigint AS disk_gb,
       (count(*) FILTER (WHERE running))::int AS running_igloos
FROM counted;

-- name: InsertCapacitySample :exec
INSERT INTO capacity_samples (at, cores, cores_committed, cores_used, memory_mb, memory_committed_mb, memory_used_mb,
    disk_gb, disk_committed_gb, disk_used_gb, running_igloos)
VALUES (@at, @cores, @cores_committed, @cores_used, @memory_mb, @memory_committed_mb, @memory_used_mb,
    @disk_gb, @disk_committed_gb, @disk_used_gb, @running_igloos)
ON CONFLICT (hourly, at) DO NOTHING;

-- name: FoldCapacitySamples :exec
-- Minute samples older than @before become one sample per hour: the highest
-- of each value in the hour (spec §12.9, hourly after 7 days).
WITH folded AS (
    DELETE FROM capacity_samples WHERE NOT capacity_samples.hourly AND capacity_samples.at < sqlc.arg(before)::timestamptz RETURNING *
)
INSERT INTO capacity_samples (at, hourly, cores, cores_committed, cores_used, memory_mb, memory_committed_mb, memory_used_mb,
    disk_gb, disk_committed_gb, disk_used_gb, running_igloos)
SELECT date_trunc('hour', f.at), true, max(f.cores), max(cores_committed), max(cores_used), max(memory_mb), max(memory_committed_mb),
       max(memory_used_mb), max(disk_gb), max(disk_committed_gb), max(disk_used_gb), max(running_igloos)
FROM folded f GROUP BY date_trunc('hour', f.at)
ON CONFLICT (hourly, at) DO UPDATE SET cores = greatest(capacity_samples.cores, excluded.cores),
    cores_committed = greatest(capacity_samples.cores_committed, excluded.cores_committed),
    cores_used = greatest(capacity_samples.cores_used, excluded.cores_used),
    memory_mb = greatest(capacity_samples.memory_mb, excluded.memory_mb),
    memory_committed_mb = greatest(capacity_samples.memory_committed_mb, excluded.memory_committed_mb),
    memory_used_mb = greatest(capacity_samples.memory_used_mb, excluded.memory_used_mb),
    disk_gb = greatest(capacity_samples.disk_gb, excluded.disk_gb),
    disk_committed_gb = greatest(capacity_samples.disk_committed_gb, excluded.disk_committed_gb),
    disk_used_gb = greatest(capacity_samples.disk_used_gb, excluded.disk_used_gb),
    running_igloos = greatest(capacity_samples.running_igloos, excluded.running_igloos);

-- name: DeleteCapacitySamplesBefore :exec
DELETE FROM capacity_samples WHERE at < @before;

-- name: CapacityHistory :many
-- The highest of each value in each @bucket_seconds from @since on, oldest
-- first, for the capacity page's 24 h, 7 d and 30 d charts.
SELECT date_bin(make_interval(secs => @bucket_seconds::int), at, timestamptz 'epoch')::timestamptz AS at,
       max(cores)::int AS cores, max(cores_committed)::int AS cores_committed, max(cores_used)::real AS cores_used,
       max(memory_mb)::bigint AS memory_mb, max(memory_committed_mb)::bigint AS memory_committed_mb, max(memory_used_mb)::bigint AS memory_used_mb,
       max(disk_gb)::bigint AS disk_gb, max(disk_committed_gb)::bigint AS disk_committed_gb, max(disk_used_gb)::bigint AS disk_used_gb,
       max(running_igloos)::int AS running_igloos
FROM capacity_samples WHERE at >= @since
GROUP BY 1 ORDER BY 1;

-- name: LatestCapacitySample :one
SELECT * FROM capacity_samples ORDER BY at DESC LIMIT 1;

-- name: AdmissionQueue :many
-- Everything waiting for admission, in the queue's order (spec §12.9), for
-- the capacity page.
SELECT i.id, i.name, i.owner_id, u.display_name AS owner_name, i.wait_action, i.wait_reason, i.wait_since, i.wait_until,
       i.wait_priority, coalesce(g.name, '') AS group_name, i.settings_json
FROM igloos i JOIN users u ON u.id = i.owner_id LEFT JOIN groups g ON g.id = i.wait_group_id
WHERE i.wait_action IS NOT NULL
ORDER BY i.wait_priority DESC, i.wait_since, i.id;

-- name: TopConsumersByPerson :many
-- Who runs the most cores now, with their memory and igloo count.
SELECT i.owner_id AS id, u.display_name AS name,
       coalesce(sum((i.settings_json->>'igloos.cores')::int), 0)::int AS cores,
       coalesce(sum((i.settings_json->>'igloos.memory_mb')::bigint), 0)::bigint AS memory_mb,
       count(*)::int AS igloos
FROM igloos i JOIN users u ON u.id = i.owner_id
WHERE i.status NOT IN ('waiting', 'stopped', 'saved', 'archived', 'error', 'deleting', 'quarantined')
GROUP BY i.owner_id, u.display_name ORDER BY 3 DESC, 2 LIMIT @top;

-- name: TopConsumersByGroup :many
-- Which billing groups run the most cores now.
SELECT g.id, g.name,
       coalesce(sum((i.settings_json->>'igloos.cores')::int), 0)::int AS cores,
       coalesce(sum((i.settings_json->>'igloos.memory_mb')::bigint), 0)::bigint AS memory_mb,
       count(*)::int AS igloos
FROM igloos i JOIN groups g ON g.id = i.billing_group_id
WHERE i.status NOT IN ('waiting', 'stopped', 'saved', 'archived', 'error', 'deleting', 'quarantined')
GROUP BY g.id, g.name ORDER BY 3 DESC, 2 LIMIT @top;

-- name: IdleRunningIgloos :many
-- Running igloos nobody has used since @before and no job or setup step runs
-- in, longest idle first: candidates to stop.
SELECT i.id, i.name, i.owner_id, u.display_name AS owner_name, i.settings_json,
       i.last_active_at AS active_at
FROM igloos i JOIN users u ON u.id = i.owner_id
WHERE i.status = 'running' AND i.last_active_at < @before
    AND NOT EXISTS (SELECT 1 FROM job_runs r WHERE r.igloo_id = i.id AND r.ended_at IS NULL)
    AND NOT EXISTS (SELECT 1 FROM igloo_setup s WHERE s.igloo_id = i.id AND s.state = 'running')
ORDER BY active_at, i.id LIMIT @top;

-- name: ClusterNodes :many
-- Admin → Cluster (spec §15.3): every node with what its igloos have
-- committed. Offline is a node not seen online since @offline_before.
SELECT n.node, n.cores, n.memory_mb, n.storage_gb, n.storage_used_gb, n.labels, n.storage_ids, n.last_seen,
       n.state_reason, n.state_at, n.drain_at, n.drain_note, n.recover_at, n.hostd_version, n.hostd_error,
       (count(i.id) FILTER (WHERE i.status IN ('running', 'stopped', 'saved', 'moving', 'starting', 'configuring', 'stopping', 'saving', 'restoring', 'quarantined')))::int AS to_move,
       (SELECT count(*) FROM gpus g WHERE g.node = n.node AND g.state <> 'missing')::int AS gpus,
       (CASE WHEN n.last_seen IS NULL OR n.last_seen < @offline_before THEN 'offline' ELSE n.state END)::text AS state,
       count(i.id)::int AS igloos,
       count(i.id) FILTER (WHERE i.status NOT IN ('waiting', 'stopped', 'saved', 'archived', 'error', 'deleting', 'quarantined'))::int AS running,
       coalesce(sum((i.settings_json->>'igloos.cores')::int) FILTER (WHERE i.status NOT IN ('waiting', 'stopped', 'saved', 'archived', 'error', 'deleting', 'quarantined')), 0)::int AS cores_committed,
       coalesce(sum((i.settings_json->>'igloos.memory_mb')::bigint) FILTER (WHERE i.status NOT IN ('waiting', 'stopped', 'saved', 'archived', 'error', 'deleting', 'quarantined')), 0)::bigint AS memory_committed_mb
FROM capacity_nodes n LEFT JOIN igloos i ON i.node = n.node AND i.status NOT IN ('archived', 'deleting') AND NOT (i.status = 'quarantined' AND i.vmid IS NULL)
GROUP BY n.node ORDER BY n.node;

-- name: SetClusterNodeLabels :one
-- What an admin sets on a node (spec §15.3): its labels.
UPDATE capacity_nodes SET labels = @labels::text[] WHERE node = @node
RETURNING node;

-- name: NodeCommitments :many
-- What running igloos have taken of each node, and how many of @owner's
-- igloos each holds, for placement (spec §15.3).
SELECT node,
       coalesce(sum((settings_json->>'igloos.cores')::int) FILTER (WHERE running), 0)::int AS cores,
       coalesce(sum((settings_json->>'igloos.memory_mb')::bigint) FILTER (WHERE running), 0)::bigint AS memory_mb,
       (count(*) FILTER (WHERE owner_id = @owner))::int AS mine
FROM (SELECT node, settings_json, owner_id,
             status NOT IN ('waiting', 'stopped', 'saved', 'archived', 'error', 'deleting', 'quarantined') AS running
      FROM igloos WHERE node <> '' AND status NOT IN ('archived', 'deleting')) i
GROUP BY node;

-- name: TemplatePlacement :one
-- The labels a node needs for igloos of this template version, what they are,
-- its number on Proxmox and its GPU driver, for placement (spec §15.3).
SELECT node_labels, kind, vmid, gpu_driver FROM templates WHERE id = @id AND version = @version;

-- name: DrainNode :one
-- Starts draining a node (spec §15.3): igloos move off it, running ones not
-- before drain_at. Draining again can only bring drain_at forward.
UPDATE capacity_nodes
SET state = 'draining', state_reason = @reason, state_at = now(), drain_note = '',
    drain_at = CASE WHEN state = 'draining' THEN least(drain_at, @drain_at) ELSE @drain_at END
WHERE node = @node AND state IN ('active', 'draining')
RETURNING node, drain_at;

-- name: ReturnNode :one
-- Returns a draining or maintenance node to service (spec §15.3).
UPDATE capacity_nodes SET state = 'active', state_reason = '', state_at = now(), drain_at = NULL, drain_note = ''
WHERE node = @node AND state IN ('draining', 'maintenance')
RETURNING node;

-- name: DrainingNodes :many
SELECT node, drain_at FROM capacity_nodes WHERE state = 'draining' ORDER BY node;

-- name: SetDrainNote :exec
-- Why a drain or recovery cannot move its next igloo, for Admin → Cluster.
UPDATE capacity_nodes SET drain_note = @note WHERE node = @node AND (state = 'draining' OR recover_at IS NOT NULL);

-- name: SetNodeMaintenance :exec
-- A drained node (spec §15.3): nothing left to move, ready for its updates.
UPDATE capacity_nodes SET state = 'maintenance', state_at = now(), drain_at = NULL, drain_note = ''
WHERE node = @node AND state = 'draining';

-- name: IgloosOnNode :many
-- The igloos a drain must move off @node: saved and stopped first, then the
-- running ones. Those that may have failed to move come last, the one tried
-- longest ago first.
SELECT i.id, i.name, i.owner_id, u.display_name AS owner_name, i.status, i.workspace_kind, (i.gpu_json <> '{}')::boolean AS has_gpu,
    i.status_at, i.error
FROM igloos i JOIN users u ON u.id = i.owner_id
WHERE i.node = @node AND i.status NOT IN ('archived', 'deleting') AND NOT (i.status = 'quarantined' AND i.vmid IS NULL)
ORDER BY i.status IN ('error', 'quarantined'), i.status = 'running', i.status_at, i.id;

-- name: IglooHasDrives :one
-- Whether an igloo has network drives attached that only nodes with
-- iglu-hostd can mount (spec §15.3 placement). A virtual machine mounts its own.
SELECT EXISTS (SELECT 1 FROM data_attachments a JOIN data_sources s ON s.id = a.source_id JOIN igloos i ON i.id = a.igloo_id
               WHERE i.id = @id AND i.workspace_kind = 'lxc' AND s.type IN ('smb', 'nfs'))::bool;

-- name: RecoverNode :one
-- An admin confirmed a failed node is powered off (spec §15.3): its igloos
-- are recovered on other nodes, one by one.
UPDATE capacity_nodes SET recover_at = coalesce(recover_at, now()), state_reason = @reason, state_at = now()
WHERE node = @node
RETURNING node;

-- name: RecoveringNodes :many
SELECT node, last_seen FROM capacity_nodes WHERE recover_at IS NOT NULL ORDER BY node;

-- name: EndRecovery :exec
UPDATE capacity_nodes SET recover_at = NULL, drain_note = '' WHERE node = @node;

-- name: HAIgloos :many
-- Igloos with a container on the cluster, for Proxmox HA (spec §15.3,
-- D-252): the same set a backup job may name. gpu: it was given a GPU of its
-- node, without which it would not start on another, so Proxmox must not try.
-- Those in error are only followed to the node their container is on.
SELECT id, vmid::int AS vmid, node, status, (gpu_json <> '{}')::boolean AS gpu
FROM igloos
WHERE vmid IS NOT NULL AND node <> ''
  AND status IN ('starting', 'configuring', 'cloning', 'running', 'stopping', 'stopped', 'saving', 'saved', 'restoring', 'moving', 'error')
ORDER BY vmid;

-- name: FollowIglooNode :execrows
-- Records a node Proxmox moved an igloo to on its own, such as an HA
-- recovery, unless Iglu changed the igloo meanwhile.
UPDATE igloos SET node = @node
WHERE id = @id AND node = @was AND status = @status;
