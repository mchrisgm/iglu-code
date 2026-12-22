-- name: GroupQuota :one
SELECT * FROM group_quotas WHERE group_id = @group_id;

-- name: GroupQuotas :many
-- Every group with a pooled quota, by group name.
SELECT sqlc.embed(q), g.name AS group_name FROM group_quotas q JOIN groups g ON g.id = q.group_id ORDER BY lower(g.name);

-- name: InsertGroupQuota :one
INSERT INTO group_quotas (group_id, running_cores, running_memory_gb, running_igloos, total_disk_gb, gpus, team_templates, sites, updated_by)
VALUES (@group_id, sqlc.narg(running_cores), sqlc.narg(running_memory_gb), sqlc.narg(running_igloos), sqlc.narg(total_disk_gb),
        sqlc.narg(gpus), sqlc.narg(team_templates), sqlc.narg(sites), sqlc.narg(updated_by))
ON CONFLICT (group_id) DO NOTHING
RETURNING *;

-- name: UpdateGroupQuota :one
-- Only at the version the caller read.
UPDATE group_quotas SET running_cores = sqlc.narg(running_cores), running_memory_gb = sqlc.narg(running_memory_gb),
    running_igloos = sqlc.narg(running_igloos), total_disk_gb = sqlc.narg(total_disk_gb), gpus = sqlc.narg(gpus),
    team_templates = sqlc.narg(team_templates), sites = sqlc.narg(sites), updated_by = sqlc.narg(updated_by),
    change_request_id = NULL, version = version + 1, updated_at = now()
WHERE group_id = @group_id AND version = @version
RETURNING *;

-- name: StampGroupQuota :exec
UPDATE group_quotas SET change_request_id = @change_request_id WHERE group_id::text = @group_id::text;

-- name: GroupQuotaUsage :one
-- What a group and every group below it use (spec §5.8): an igloo counts
-- against its billing group and every ancestor. Cores, memory, igloos and
-- GPUs count running igloos; disk counts every igloo that has a disk; sites
-- count the hosted sites not ended. Waiting requests count once admitted.
-- Disk is the size given to the igloo plus what its save points take, in
-- whole GB (D-605).
WITH RECURSIVE below (group_id, depth) AS (
    SELECT @group_id::uuid, 0
    UNION
    SELECT p.group_id, b.depth + 1 FROM below b JOIN group_parents p ON p.parent_group_id = b.group_id WHERE b.depth < 10
), counted AS (
    SELECT i.status, i.status NOT IN ('waiting', 'stopped', 'saved', 'archived', 'error', 'deleting', 'quarantined') AS running,
           coalesce((i.settings_json->>'igloos.cores')::int, 0) AS cores,
           coalesce((i.settings_json->>'igloos.memory_mb')::int, 0) AS memory_mb,
           coalesce((i.settings_json->>'igloos.disk_gb')::int, 0) + ceil(i.save_points_bytes / 1073741824.0)::int AS disk_gb,
           coalesce((i.gpu_json->>'count')::int, 0) AS gpus
    FROM igloos i WHERE i.billing_group_id IN (SELECT group_id FROM below)
)
SELECT coalesce(sum(cores) FILTER (WHERE running), 0)::int AS running_cores,
       coalesce(sum(memory_mb) FILTER (WHERE running), 0)::int AS running_memory_mb,
       (count(*) FILTER (WHERE running))::int AS running_igloos,
       coalesce(sum(disk_gb) FILTER (WHERE status NOT IN ('waiting', 'archived', 'deleting')), 0)::int AS total_disk_gb,
       coalesce(sum(gpus) FILTER (WHERE running), 0)::int AS gpus,
       (SELECT count(*) FROM sites s JOIN igloos i ON i.id = s.igloo_id
        WHERE s.ended_at IS NULL AND i.billing_group_id IN (SELECT group_id FROM below))::int AS sites
FROM counted;

-- name: QuotaChain :many
-- The pooled quotas up a billing group's chain, itself first, locked so two
-- admissions cannot both take the last of a pool (spec §12.9).
WITH RECURSIVE up (group_id, depth) AS (
    SELECT @group_id::uuid, 0
    UNION
    SELECT p.parent_group_id, u.depth + 1 FROM up u JOIN group_parents p ON p.group_id = u.group_id WHERE u.depth < 10
)
SELECT sqlc.embed(q), g.name AS group_name FROM group_quotas q JOIN groups g ON g.id = q.group_id
WHERE q.group_id IN (SELECT group_id FROM up)
ORDER BY (SELECT min(depth) FROM up WHERE up.group_id = q.group_id), q.group_id
FOR UPDATE OF q;

-- name: GroupRunningIgloos :many
-- A team's running igloos for its owners (spec §5.8): those billed to the
-- group or a group below it, longest idle first.
WITH RECURSIVE below (group_id, depth) AS (
    SELECT @group_id::uuid, 0
    UNION
    SELECT p.group_id, b.depth + 1 FROM below b JOIN group_parents p ON p.parent_group_id = b.group_id WHERE b.depth < 10
)
SELECT i.id, i.name, i.owner_id, u.display_name AS owner_name, i.settings_json,
       i.last_active_at AS active_at
FROM igloos i JOIN users u ON u.id = i.owner_id
WHERE i.status = 'running' AND i.billing_group_id IN (SELECT group_id FROM below)
ORDER BY active_at, i.id;

-- name: InsertGroupQuotaSample :exec
INSERT INTO group_quota_samples (group_id, at, running_cores, running_memory_mb, running_igloos, total_disk_gb, gpus, sites)
VALUES (@group_id, @at, @running_cores, @running_memory_mb, @running_igloos, @total_disk_gb, @gpus, @sites)
ON CONFLICT (group_id, at) DO NOTHING;

-- name: DeleteGroupQuotaSamplesBefore :exec
DELETE FROM group_quota_samples WHERE at < @before;

-- name: GroupQuotaSamplesSince :many
-- Samples of every group with quotas since @since, for the 90% rule.
SELECT * FROM group_quota_samples WHERE at >= @since ORDER BY group_id, at;

-- name: GroupQuotaHistory :many
-- A group's use, the highest in each hour, since @since (spec §5.8).
SELECT date_trunc('hour', at)::timestamptz AS hour, max(running_cores)::int AS running_cores,
       max(running_memory_mb)::int AS running_memory_mb, max(running_igloos)::int AS running_igloos,
       max(total_disk_gb)::int AS total_disk_gb, max(gpus)::int AS gpus, max(sites)::int AS sites
FROM group_quota_samples WHERE group_id = @group_id AND at >= @since
GROUP BY 1 ORDER BY 1;

-- name: GroupOwnerIDs :many
SELECT user_id FROM group_owners WHERE group_id = @group_id ORDER BY user_id;

-- name: FallbackBillingGroup :one
-- The billing group of someone whose cores no group grants (spec §5.8): one
-- of their own groups, first one with a pooled quota up its chain, then one
-- they were put in before a built-in one.
WITH RECURSIVE up (mine, group_id, depth) AS (
    SELECT m, m, 0 FROM member_groups_of(@person::uuid) AS m
    UNION
    SELECT u.mine, p.parent_group_id, u.depth + 1 FROM up u JOIN group_parents p ON p.group_id = u.group_id WHERE u.depth < 10
)
SELECT g.id FROM up JOIN groups g ON g.id = up.mine LEFT JOIN group_quotas q ON q.group_id = up.group_id
GROUP BY g.id, g.is_builtin, g.name
ORDER BY count(q.group_id) > 0 DESC, g.is_builtin, lower(g.name)
LIMIT 1;

-- name: BillingChoices :many
-- The groups someone is in, themselves or through a group below, and the
-- built-in one everyone is in, by name (spec §14.2).
WITH RECURSIVE up (group_id, depth) AS (
    SELECT m, 0 FROM member_groups_of(@person::uuid) AS m
    UNION
    SELECT p.parent_group_id, u.depth + 1 FROM up u JOIN group_parents p ON p.group_id = u.group_id WHERE u.depth < 10
)
SELECT id, name, is_builtin FROM groups WHERE is_builtin OR id IN (SELECT group_id FROM up) ORDER BY lower(name), id;

-- name: SetIglooBillingGroup :execrows
-- Moves a stopped or saved igloo to another billing group (spec §14.2); its
-- hours so far stay with the one before.
UPDATE igloos SET billing_group_id = @billing_group_id WHERE id = @id AND status IN ('stopped', 'saved');
