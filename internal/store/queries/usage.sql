-- name: MinuteSampled :one
SELECT EXISTS (SELECT 1 FROM usage_samples WHERE minute = @minute);

-- name: SampleUsage :exec
-- One row per igloo with a disk (or an archive) for this minute (spec §14.1),
-- billed as it stands now (§14.2): its billing group's cost centre, else its
-- owner's, else the default. @vmids, @cpu and @memory_mb are what Proxmox says
-- each container uses, and @stopped the ones it says are down, as while an
-- igloo is restored or moved. A practice igloo is nobody's to pay for (§29.3).
-- @gpu_igloos, @gpu_used and @gpu_memory are what the agents of igloos with a
-- GPU say of it, in percent, with -1 for what they cannot (§12.17).
WITH guest AS (
    SELECT unnest(@vmids::int[]) AS vmid, unnest(@cpu::real[]) AS cpu, unnest(@memory_mb::int[]) AS memory_mb
), gpu AS (
    SELECT unnest(@gpu_igloos::uuid[]) AS igloo_id, nullif(unnest(@gpu_used::real[]), -1) AS used, nullif(unnest(@gpu_memory::real[]), -1) AS memory
), i AS (
    SELECT igloos.*, status NOT IN ('waiting', 'queued', 'creating', 'stopped', 'saved', 'archived', 'error', 'deleting', 'quarantined')
           AND NOT coalesce(vmid = ANY(@stopped::int[]), false) AS running
    FROM igloos WHERE (vmid IS NOT NULL OR archive_ref <> '') AND NOT practice
)
INSERT INTO usage_samples (igloo_id, minute, user_id, billing_group_id, cost_centre, igloo_name, template_id, status, running,
    cores, memory_mb, disk_gb, cpu_used, memory_used_mb, save_points_bytes, archive_bytes, backups_bytes, published_bytes, gpu_model, gpus, gpu_used, gpu_memory_used, windows)
SELECT i.id, @minute, i.owner_id, i.billing_group_id,
       coalesce(nullif(g.cost_centre, ''), nullif(u.cost_centre, ''), @default_cost_centre::text),
       i.name, i.template_id, i.status, i.running,
       coalesce((i.settings_json->>'igloos.cores')::int, 0), coalesce((i.settings_json->>'igloos.memory_mb')::int, 0),
       CASE WHEN i.vmid IS NULL THEN 0 ELSE coalesce((i.settings_json->>'igloos.disk_gb')::int, 0) END,
       coalesce(guest.cpu, 0), coalesce(guest.memory_mb, 0), i.save_points_bytes, i.archive_bytes, i.backups_bytes,
       coalesce((SELECT sum(v.bytes) FROM site_versions v JOIN sites s ON s.id = v.site_id WHERE s.igloo_id = i.id AND s.ended_at IS NULL), 0)::bigint,
       coalesce(i.gpu_json->>'model', ''), coalesce((i.gpu_json->>'count')::int, 0), gpu.used, gpu.memory, i.workspace_kind = 'vm_windows'
FROM i JOIN users u ON u.id = i.owner_id LEFT JOIN groups g ON g.id = i.billing_group_id
LEFT JOIN guest ON guest.vmid = i.vmid AND i.running
LEFT JOIN gpu ON gpu.igloo_id = i.id AND i.running
ON CONFLICT (igloo_id, minute) DO NOTHING;

-- name: GPUUseByModel :many
-- How busy the GPUs of running igloos were in the newest minute, by model, 0 to
-- 1 (spec §19.2). A model whose driver does not say is left out, as when a
-- program has one of its slices open, and so is a minute long past.
SELECT gpu_model, (avg(gpu_used) / 100)::float8 AS used FROM usage_samples
WHERE minute = (SELECT max(minute) FROM usage_samples) AND minute > now() - interval '5 minutes' AND running
GROUP BY gpu_model HAVING count(gpu_used) > 0 AND NOT bool_or(gpu_used IS NULL AND gpu_memory_used IS NOT NULL) ORDER BY gpu_model;

-- name: IglooGPUUse :many
-- An igloo's use of its GPUs, 0 to 1, averaged over periods of @seconds from
-- @since on, by the number of the period; -1 where nobody could say, as when a
-- program had a slice open in it.
SELECT floor(extract(epoch FROM minute - @since::timestamptz) / @seconds::int)::int AS period,
       (CASE WHEN bool_or(gpu_used IS NULL AND gpu_memory_used IS NOT NULL) THEN -1 ELSE coalesce(avg(gpu_used) / 100, -1) END)::float8 AS used, coalesce(avg(gpu_memory_used) / 100, -1)::float8 AS memory
FROM usage_samples WHERE igloo_id = @igloo_id AND minute >= @since::timestamptz AND gpus > 0 AND running
GROUP BY period ORDER BY period;

-- name: SampleTeamTemplates :exec
-- The same for each version of a team template until its container is gone.
-- It is nobody's igloo: its disk is billed to the group it belongs to (spec
-- §12.16), under the id of its publishing.
INSERT INTO usage_samples (igloo_id, minute, billing_group_id, cost_centre, igloo_name, template_id, status, running, cores, memory_mb, disk_gb)
SELECT t.build_id::uuid, @minute, t.owner_group_id, coalesce(nullif(g.cost_centre, ''), @default_cost_centre::text),
       t.name || ' ' || t.version, t.id, 'template', false, 0, 0, t.disk_gb
FROM templates t LEFT JOIN groups g ON g.id = t.owner_group_id
WHERE t.scope = 'team' AND t.container_gone_at IS NULL
ON CONFLICT (igloo_id, minute) DO NOTHING;

-- name: UsageFoldedTo :one
-- The newest hour with usage rows; none before the first.
SELECT max(hour)::timestamptz AS hour FROM usage_hourly HAVING max(hour) IS NOT NULL;

-- name: FoldUsage :exec
-- Works out the hours since @since again from what was recorded in them, so a
-- pass can be repeated. Who an hour is billed to is set by its first minute
-- and never changed. The AI services are pairs of a provider and one of its
-- hosts, or a suffix that begins with a dot.
WITH s AS (
    SELECT us.igloo_id, date_trunc('hour', us.minute) AS hour,
           (array_agg(us.user_id ORDER BY us.minute))[1] AS user_id,
           (array_agg(us.billing_group_id ORDER BY us.minute))[1] AS billing_group_id,
           (array_agg(us.cost_centre ORDER BY us.minute))[1] AS cost_centre,
           (array_agg(us.igloo_name ORDER BY us.minute DESC))[1] AS igloo_name,
           (array_agg(us.template_id ORDER BY us.minute))[1] AS template_id,
           coalesce(sum(cores) FILTER (WHERE running), 0) / 60.0 AS cores,
           coalesce(sum(cpu_used) FILTER (WHERE running), 0) / 60.0 AS cores_used,
           coalesce(sum(memory_mb) FILTER (WHERE running), 0) / 61440.0 AS memory,
           coalesce(sum(memory_used_mb) FILTER (WHERE running), 0) / 61440.0 AS memory_used,
           sum(disk_gb) / 60.0 AS disk,
           sum(save_points_bytes) / 64424509440.0 AS save_points,
           sum(archive_bytes) / 64424509440.0 AS archive,
           sum(backups_bytes) / 64424509440.0 AS backups,
           sum(published_bytes) / 64424509440.0 AS published,
           coalesce(sum(gpus) FILTER (WHERE running), 0) / 60.0 AS gpu,
           max(gpu_model) AS gpu_model,
           count(*) FILTER (WHERE running AND windows) / 60.0 AS windows
    FROM usage_samples us WHERE us.minute >= @since GROUP BY 1, 2
), egress AS (
    SELECT eu.igloo_id, date_trunc('hour', eu.minute) AS hour, eu.host, sum(eu.connections) AS connections, sum(eu.bytes_up + eu.bytes_down) AS bytes
    FROM egress_usage eu WHERE eu.minute >= @since GROUP BY 1, 2, 3
), egressed AS (
    SELECT igloo_id, hour, sum(bytes) AS bytes FROM egress GROUP BY 1, 2
), ai AS (
    SELECT igloo_id, hour, jsonb_object_agg(provider, connections) AS requests, sum(bytes) AS bytes FROM (
        SELECT m.igloo_id, m.hour, m.provider, sum(m.connections) AS connections, sum(m.bytes) AS bytes
        FROM (SELECT DISTINCT e.*, p.provider -- once, however many of a provider's hosts match
              FROM egress e JOIN (SELECT unnest(@ai_providers::text[]) AS provider, unnest(@ai_hosts::text[]) AS host) p
                ON e.host = p.host OR (left(p.host, 1) = '.' AND right(e.host, length(p.host)) = p.host)) m
        GROUP BY 1, 2, 3) x
    GROUP BY 1, 2
), data AS (
    SELECT igloo_id, hour, sum(bytes_up + bytes_down) AS bytes FROM data_usage du WHERE du.hour >= @since GROUP BY 1, 2
), site AS (
    SELECT s.igloo_id, h.hour, sum(h.requests)::bigint AS requests, sum(h.bytes) AS bytes
    FROM site_request_hours h JOIN sites s ON s.id = h.site_id WHERE h.hour >= @since GROUP BY 1, 2
), job AS (
    SELECT r.igloo_id, h.hour, sum(extract(epoch FROM least(coalesce(r.ended_at, @now::timestamptz), h.hour + interval '1 hour') - greatest(r.started_at, h.hour))) / 3600 AS hours
    FROM job_runs r CROSS JOIN LATERAL generate_series(greatest(date_trunc('hour', r.started_at), @since::timestamptz),
        coalesce(r.ended_at, @now::timestamptz), interval '1 hour') AS h (hour)
    WHERE r.started_at IS NOT NULL AND coalesce(r.ended_at, @now::timestamptz) > @since GROUP BY 1, 2
)
INSERT INTO usage_hourly AS u (igloo_id, hour, user_id, billing_group_id, cost_centre, igloo_name, template_id,
    cpu_core_hours_alloc, cpu_core_hours_used, mem_gb_hours_alloc, mem_gb_hours_used,
    disk_gb_hours_rootfs, disk_gb_hours_snapshots, disk_gb_hours_archive, disk_gb_hours_backup, disk_gb_hours_published,
    egress_gb, data_gb, ai_requests_json, ai_gb, site_requests, site_gb, job_hours, gpu_hours_json, windows_vm_hours)
SELECT s.igloo_id, s.hour, s.user_id, s.billing_group_id, s.cost_centre, s.igloo_name, s.template_id,
       s.cores, s.cores_used, s.memory, s.memory_used, s.disk, s.save_points, s.archive, s.backups, s.published,
       coalesce(egressed.bytes, 0) / 1073741824.0, coalesce(data.bytes, 0) / 1073741824.0,
       coalesce(ai.requests, '{}'), coalesce(ai.bytes, 0) / 1073741824.0,
       coalesce(site.requests, 0), coalesce(site.bytes, 0) / 1073741824.0, coalesce(job.hours, 0),
       CASE WHEN s.gpu > 0 THEN jsonb_build_object(s.gpu_model, s.gpu) ELSE '{}' END, s.windows
FROM s LEFT JOIN egressed USING (igloo_id, hour) LEFT JOIN ai USING (igloo_id, hour) LEFT JOIN data USING (igloo_id, hour)
LEFT JOIN site USING (igloo_id, hour) LEFT JOIN job USING (igloo_id, hour)
ON CONFLICT (igloo_id, hour) DO UPDATE SET igloo_name = excluded.igloo_name,
    cpu_core_hours_alloc = excluded.cpu_core_hours_alloc, cpu_core_hours_used = excluded.cpu_core_hours_used,
    mem_gb_hours_alloc = excluded.mem_gb_hours_alloc, mem_gb_hours_used = excluded.mem_gb_hours_used,
    disk_gb_hours_rootfs = excluded.disk_gb_hours_rootfs, disk_gb_hours_snapshots = excluded.disk_gb_hours_snapshots,
    disk_gb_hours_archive = excluded.disk_gb_hours_archive, disk_gb_hours_backup = excluded.disk_gb_hours_backup,
    disk_gb_hours_published = excluded.disk_gb_hours_published, egress_gb = excluded.egress_gb, data_gb = excluded.data_gb,
    ai_requests_json = excluded.ai_requests_json, ai_gb = excluded.ai_gb, site_requests = excluded.site_requests,
    site_gb = excluded.site_gb, job_hours = excluded.job_hours, gpu_hours_json = excluded.gpu_hours_json,
    windows_vm_hours = excluded.windows_vm_hours;

-- name: PurgeUsageSamples :execrows
DELETE FROM usage_samples WHERE (igloo_id, minute) IN (
    SELECT s.igloo_id, s.minute FROM usage_samples s
    WHERE s.minute < @before
      AND NOT EXISTS (SELECT 1 FROM igloos h WHERE h.legal_hold AND (h.id = s.igloo_id OR h.owner_id = s.user_id))
    LIMIT @max_rows);

-- name: PurgeUsageHourly :execrows
DELETE FROM usage_hourly WHERE (igloo_id, hour) IN (
    SELECT u.igloo_id, u.hour FROM usage_hourly u
    WHERE u.hour < @before
      AND NOT EXISTS (SELECT 1 FROM igloos h WHERE h.legal_hold AND (h.id = u.igloo_id OR h.owner_id = u.user_id))
    LIMIT @max_rows);

-- name: RecordBackupBytes :exec
-- What each igloo's backups take now and, when it should have them, the time
-- of its newest; one not named has none and needs none. An igloo on a node
-- that did not answer keeps what was listed last.
WITH sizes AS (SELECT unnest(@igloo_ids::uuid[]) AS id, unnest(@bytes::bigint[]) AS bytes, unnest(@since::timestamptz[]) AS since)
UPDATE igloos i SET backups_bytes = n.bytes, backup_gap_since = n.since
FROM (SELECT igloos.id, coalesce(sizes.bytes, 0) AS bytes, sizes.since FROM igloos LEFT JOIN sizes ON sizes.id = igloos.id
      WHERE NOT (igloos.node = ANY(@unreachable::text[]))) n
WHERE i.id = n.id AND (i.backups_bytes <> n.bytes OR i.backup_gap_since IS DISTINCT FROM n.since);

-- name: InsertUsageRates :one
INSERT INTO usage_rates (effective_from, currency, basis, per_vcpu_hour_running, per_gb_ram_hour_running, per_gb_day_disk, per_gb_day_snapshot,
    per_gb_day_archive, per_gb_day_backup, per_gb_egress, per_windows_vm_hour, per_ai_request_json, per_gpu_hour_json, created_by)
VALUES (@effective_from, @currency, @basis, @per_vcpu_hour_running, @per_gb_ram_hour_running, @per_gb_day_disk, @per_gb_day_snapshot,
    @per_gb_day_archive, @per_gb_day_backup, @per_gb_egress, @per_windows_vm_hour, @per_ai_request_json, @per_gpu_hour_json, @created_by)
RETURNING *;

-- name: LockUsageRates :exec
-- One change of rates at a time: each is checked against the others.
LOCK TABLE usage_rates IN SHARE ROW EXCLUSIVE MODE;

-- name: ListUsageRates :many
SELECT sqlc.embed(r), coalesce(u.display_name, '')::text AS created_by_name
FROM usage_rates r LEFT JOIN users u ON u.id = r.created_by ORDER BY r.effective_from DESC;

-- name: DeleteUsageRates :execrows
DELETE FROM usage_rates WHERE id = @id AND effective_from > @now;

-- name: UsageReport :many
-- What was used and what it cost, for each month, day, igloo, person, group,
-- cost centre or template, and currency. An hour is in the reach of someone
-- who may see everything, its person, its billing group or its cost centre.
-- Hours without a person are team templates', which are no igloos.
WITH u AS (
    SELECT c.*, CASE @group_by::text
               WHEN 'month' THEN to_char(c.hour AT TIME ZONE @tz::text, 'YYYY-MM')
               WHEN 'day' THEN to_char(c.hour AT TIME ZONE @tz::text, 'YYYY-MM-DD')
               WHEN 'igloo' THEN c.igloo_id::text
               WHEN 'user' THEN coalesce(c.user_id::text, '')
               WHEN 'group' THEN coalesce(c.billing_group_id::text, '')
               WHEN 'cost_centre' THEN c.cost_centre
               WHEN 'template' THEN c.template_id
               -- One line per person and cost centre and month.
               ELSE to_char(c.hour AT TIME ZONE @tz::text, 'YYYY-MM') || ' ' || coalesce(c.user_id::text, '') || ' ' || c.cost_centre END AS key
    FROM usage_costs c
    WHERE c.hour >= @from_hour AND c.hour < @to_hour
      AND (@everywhere::bool OR c.user_id = sqlc.narg(reach_user) OR c.billing_group_id = ANY(@reach_groups::uuid[]) OR c.cost_centre = ANY(@reach_cost_centres::text[]))
      AND (sqlc.narg(user_id)::uuid IS NULL OR c.user_id = sqlc.narg(user_id))
      AND (sqlc.narg(group_id)::uuid IS NULL OR c.billing_group_id = sqlc.narg(group_id))
      AND (sqlc.narg(igloo_id)::uuid IS NULL OR c.igloo_id = sqlc.narg(igloo_id))
      AND (sqlc.narg(cost_centre)::text IS NULL OR c.cost_centre = sqlc.narg(cost_centre))
      AND (sqlc.narg(template_id)::text IS NULL OR c.template_id = sqlc.narg(template_id))
)
SELECT u.key::text AS key, u.currency::text AS currency,
       -- What a person reads instead of an id.
       coalesce(CASE @group_by::text
           WHEN 'igloo' THEN (array_agg(u.igloo_name ORDER BY u.hour DESC))[1]
           WHEN 'group' THEN (SELECT g.name FROM groups g WHERE g.id = (array_agg(u.billing_group_id))[1])
           WHEN 'template' THEN (SELECT t.name FROM templates t WHERE t.id = u.key ORDER BY t.built_at DESC LIMIT 1)
           WHEN 'month' THEN NULL WHEN 'day' THEN NULL WHEN 'cost_centre' THEN u.key
           ELSE CASE WHEN (array_agg(u.user_id))[1] IS NULL THEN 'Team templates'
                ELSE (SELECT p.display_name FROM users p WHERE p.id = (array_agg(u.user_id))[1]) END END, '')::text AS label,
       min(u.cost_centre)::text AS cost_centre, (array_agg(u.user_id))[1]::uuid AS user_id,
       (count(DISTINCT u.igloo_id) FILTER (WHERE u.user_id IS NOT NULL))::int AS igloos,
       sum(cpu_core_hours_alloc)::float8 AS core_hours, sum(cpu_core_hours_used)::float8 AS core_hours_used,
       sum(mem_gb_hours_alloc)::float8 AS memory_gb_hours, sum(mem_gb_hours_used)::float8 AS memory_gb_hours_used,
       sum(disk_gb_hours_rootfs)::float8 AS disk_gb_hours, sum(disk_gb_hours_snapshots)::float8 AS snapshot_gb_hours,
       sum(disk_gb_hours_archive)::float8 AS archive_gb_hours, sum(disk_gb_hours_backup)::float8 AS backup_gb_hours,
       sum(disk_gb_hours_published)::float8 AS published_gb_hours,
       sum(egress_gb)::float8 AS egress_gb, sum(data_gb)::float8 AS data_gb, sum(ai_gb)::float8 AS ai_gb,
       sum((SELECT coalesce(sum(e.value::float8), 0) FROM jsonb_each_text(u.ai_requests_json) e))::float8 AS ai_requests,
       sum(site_requests)::float8 AS site_requests, sum(site_gb)::float8 AS site_gb, sum(job_hours)::float8 AS job_hours,
       sum((SELECT coalesce(sum(e.value::float8), 0) FROM jsonb_each_text(u.gpu_hours_json) e))::float8 AS gpu_hours,
       sum(windows_vm_hours)::float8 AS windows_vm_hours,
       sum(cpu_cost)::float8 AS cpu_cost, sum(memory_cost)::float8 AS memory_cost,
       sum(disk_cost)::float8 AS disk_cost, sum(snapshot_cost)::float8 AS snapshot_cost,
       sum(archive_cost)::float8 AS archive_cost, sum(backup_cost)::float8 AS backup_cost,
       sum(egress_cost)::float8 AS egress_cost, sum(ai_cost)::float8 AS ai_cost,
       sum(gpu_cost)::float8 AS gpu_cost, sum(windows_cost)::float8 AS windows_cost
FROM u GROUP BY u.key, u.currency ORDER BY u.key, u.currency;

-- name: UsageHours :many
-- Every hour the report counts, oldest first, a page at a time: the rows
-- after @after_hour and @after_igloo.
SELECT sqlc.embed(c), coalesce(u.display_name, '')::text AS user_name, coalesce(u.email, '')::text AS user_email, coalesce(g.name, '')::text AS group_name
FROM usage_costs c LEFT JOIN users u ON u.id = c.user_id LEFT JOIN groups g ON g.id = c.billing_group_id
WHERE c.hour >= @from_hour AND c.hour < @to_hour AND (c.hour, c.igloo_id) > (@after_hour::timestamptz, @after_igloo::uuid)
  AND (@everywhere::bool OR c.user_id = sqlc.narg(reach_user) OR c.billing_group_id = ANY(@reach_groups::uuid[]) OR c.cost_centre = ANY(@reach_cost_centres::text[]))
  AND (sqlc.narg(user_id)::uuid IS NULL OR c.user_id = sqlc.narg(user_id))
  AND (sqlc.narg(group_id)::uuid IS NULL OR c.billing_group_id = sqlc.narg(group_id))
  AND (sqlc.narg(igloo_id)::uuid IS NULL OR c.igloo_id = sqlc.narg(igloo_id))
  AND (sqlc.narg(cost_centre)::text IS NULL OR c.cost_centre = sqlc.narg(cost_centre))
  AND (sqlc.narg(template_id)::text IS NULL OR c.template_id = sqlc.narg(template_id))
ORDER BY c.hour, c.igloo_id LIMIT @max_rows;

-- name: CostsByUserSince :many
-- What people's igloos cost since a time, each currency apart, the earliest
-- first. Hours without a price are left out.
SELECT c.user_id, c.currency::text AS currency, sum(c.cpu_cost + c.memory_cost + c.disk_cost + c.snapshot_cost + c.archive_cost
    + c.backup_cost + c.egress_cost + c.ai_cost + c.gpu_cost + c.windows_cost)::float8 AS total
FROM usage_costs c
WHERE c.user_id = ANY(@users::uuid[]) AND c.hour >= @from_hour AND c.currency <> ''
GROUP BY c.user_id, c.currency
ORDER BY c.user_id, min(c.hour);
