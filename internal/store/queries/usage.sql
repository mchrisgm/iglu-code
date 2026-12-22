-- name: MinuteSampled :one
SELECT EXISTS (SELECT 1 FROM usage_samples WHERE minute = @minute);

-- name: SampleUsage :exec
-- One row per igloo with a disk (or an archive) for this minute (spec §14.1),
-- billed as it stands now (§14.2): its billing group's cost centre, else its
-- owner's, else the default. @vmids, @cpu and @memory_mb are what Proxmox says
-- each container uses. A practice igloo is nobody's to pay for (§29.3).
WITH guest AS (
    SELECT unnest(@vmids::int[]) AS vmid, unnest(@cpu::real[]) AS cpu, unnest(@memory_mb::int[]) AS memory_mb
), i AS (
    SELECT igloos.*, status NOT IN ('waiting', 'queued', 'creating', 'stopped', 'saved', 'archived', 'error', 'deleting', 'quarantined') AS running
    FROM igloos WHERE (vmid IS NOT NULL OR status = 'archived') AND NOT practice
)
INSERT INTO usage_samples (igloo_id, minute, user_id, billing_group_id, cost_centre, igloo_name, template_id, status, running,
    cores, memory_mb, disk_gb, cpu_used, memory_used_mb, save_points_bytes, backups_bytes, published_bytes, gpu_model, gpus, windows)
SELECT i.id, @minute, i.owner_id, i.billing_group_id,
       coalesce(nullif(g.cost_centre, ''), nullif(u.cost_centre, ''), @default_cost_centre::text),
       i.name, i.template_id, i.status, i.running,
       coalesce((i.settings_json->>'igloos.cores')::int, 0), coalesce((i.settings_json->>'igloos.memory_mb')::int, 0),
       CASE WHEN i.vmid IS NULL THEN 0 ELSE coalesce((i.settings_json->>'igloos.disk_gb')::int, 0) END,
       coalesce(guest.cpu, 0), coalesce(guest.memory_mb, 0), i.save_points_bytes, i.backups_bytes,
       coalesce((SELECT sum(v.bytes) FROM site_versions v JOIN sites s ON s.id = v.site_id WHERE s.igloo_id = i.id AND s.ended_at IS NULL), 0)::bigint,
       coalesce(i.gpu_json->>'model', ''), coalesce((i.gpu_json->>'count')::int, 0), i.workspace_kind = 'vm_windows'
FROM i JOIN users u ON u.id = i.owner_id LEFT JOIN groups g ON g.id = i.billing_group_id
LEFT JOIN guest ON guest.vmid = i.vmid AND i.running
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
        SELECT e.igloo_id, e.hour, p.provider, sum(e.connections) AS connections, sum(e.bytes) AS bytes
        FROM egress e JOIN (SELECT DISTINCT unnest(@ai_providers::text[]) AS provider, unnest(@ai_hosts::text[]) AS host) p
          ON e.host = p.host OR (left(p.host, 1) = '.' AND right(e.host, length(p.host)) = p.host)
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
-- What each igloo's backups take now; one not named has none. An igloo on a
-- node that did not answer keeps what was listed last.
WITH sizes AS (SELECT unnest(@igloo_ids::uuid[]) AS id, unnest(@bytes::bigint[]) AS bytes)
UPDATE igloos i SET backups_bytes = n.bytes
FROM (SELECT igloos.id, coalesce(sizes.bytes, 0) AS bytes FROM igloos LEFT JOIN sizes ON sizes.id = igloos.id
      WHERE NOT (igloos.node = ANY(@unreachable::text[]))) n
WHERE i.id = n.id AND i.backups_bytes <> n.bytes;
