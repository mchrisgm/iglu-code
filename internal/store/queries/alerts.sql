-- name: AnomalyRules :many
SELECT * FROM anomaly_rules ORDER BY lower(name);

-- name: AnomalyRule :one
SELECT * FROM anomaly_rules WHERE id = @id;

-- name: InsertAnomalyRule :exec
INSERT INTO anomaly_rules (id, name, description, signal, condition_json, window_minutes, threshold, severity, scope_group_ids, exempt_group_ids, actions, cooldown_minutes, enabled)
VALUES (@id, @name, @description, @signal, @condition_json, @window_minutes, @threshold, @severity, @scope_group_ids, @exempt_group_ids, @actions, @cooldown_minutes, @enabled);

-- name: UpdateAnomalyRule :execrows
UPDATE anomaly_rules SET name = @name, description = @description, condition_json = @condition_json, window_minutes = @window_minutes,
    threshold = @threshold, severity = @severity, scope_group_ids = @scope_group_ids, exempt_group_ids = @exempt_group_ids, actions = @actions,
    cooldown_minutes = @cooldown_minutes, enabled = @enabled, version = version + 1, updated_at = now()
WHERE id = @id AND version = @version;

-- name: DeleteAnomalyRule :execrows
DELETE FROM anomaly_rules WHERE id = @id AND NOT builtin;

-- name: FalseAlarmsByGroup :many
-- Groups with at least @least false alarms of a rule about their own members,
-- or about the group itself, and all its alerts of the rule, of those the
-- viewer may see. Everyone is no group to exempt.
WITH a AS (
    SELECT t.rule_id, t.user_id, nullif(t.subject_json->>'group_id', '')::uuid AS group_id,
        count(*) FILTER (WHERE t.status = 'false_positive') AS false_alarms, count(*) AS alerts
    FROM alerts t WHERE t.first_at > @since AND t.rule_id IN (SELECT x.rule_id FROM alerts x WHERE x.status = 'false_positive' AND x.first_at > @since)
        AND alert_shown(t.user_id, t.igloo_id, t.subject_json, @viewer::uuid, @everywhere::bool, @cost_centres::text[], @groups::uuid[], @barred::uuid[], @opened::uuid[])
    GROUP BY 1, 2, 3
), g AS (
    SELECT a.rule_id, m.id AS group_id, a.false_alarms, a.alerts FROM a CROSS JOIN LATERAL member_groups_of(a.user_id) AS m(id) WHERE a.user_id IS NOT NULL
    UNION ALL
    SELECT a.rule_id, a.group_id, a.false_alarms, a.alerts FROM a WHERE a.group_id IS NOT NULL
)
SELECT g.rule_id, g.group_id::uuid AS group_id, groups.name, sum(g.false_alarms)::int AS false_alarms, sum(g.alerts)::int AS alerts
FROM g JOIN groups ON groups.id = g.group_id AND NOT (groups.is_builtin AND groups.name = 'Everyone')
GROUP BY 1, 2, 3 HAVING sum(g.false_alarms) >= @least::int
ORDER BY 1, 4 DESC, 5, lower(groups.name);

-- name: ExistingPatterns :many
SELECT id FROM dlp_patterns WHERE id = ANY(@ids::text[]);

-- name: RulesNamingGroup :many
SELECT name FROM anomaly_rules WHERE @group_id::uuid = ANY(scope_group_ids) OR @group_id::uuid = ANY(exempt_group_ids) ORDER BY lower(name);

-- name: PeopleInGroups :many
-- Which of these people are in one of the groups. The caller adds the groups below.
SELECT DISTINCT p.id::uuid AS id FROM unnest(@people::uuid[]) AS p(id) CROSS JOIN LATERAL member_groups_of(p.id) AS g(id) WHERE g.id = ANY(@groups::uuid[]);

-- name: BusyIgloos :many
-- Igloos that used more of what they were given than a percentage, on average
-- and measured in most of the window's minutes; @below turns it round. Nobody
-- used one since the window began when its last activity is older. An igloo
-- whose GPU has memory in use but no figure has a slice that a program holds,
-- which may be busy.
WITH m AS (
    SELECT s.igloo_id, s.user_id, s.minute, (CASE @metric::text
               WHEN 'cpu' THEN 100 * s.cpu_used / nullif(s.cores, 0)
               WHEN 'memory' THEN 100.0 * s.memory_used_mb / nullif(s.memory_mb, 0)
               ELSE CASE WHEN s.gpus > 0 THEN s.gpu_used END END)::float8 AS used,
           @metric NOT IN ('cpu', 'memory') AND s.gpu_used IS NULL AND s.gpu_memory_used IS NOT NULL AS unsure
    FROM usage_samples s WHERE s.minute > @since AND s.running
)
SELECT m.igloo_id, m.user_id, avg(m.used)::float8 AS value, max(m.minute)::timestamptz AS last
FROM m JOIN igloos i ON i.id = m.igloo_id
WHERE (NOT @no_interactive::bool OR i.last_active_at <= @since)
  AND (NOT @no_job::bool OR NOT EXISTS (SELECT 1 FROM job_runs r WHERE r.igloo_id = m.igloo_id AND r.started_at IS NOT NULL AND (r.ended_at IS NULL OR r.ended_at > @since)))
GROUP BY m.igloo_id, m.user_id
HAVING count(m.used) >= @samples::int AND NOT bool_or(m.unsure) AND CASE WHEN @below::bool THEN avg(m.used) < @threshold::float8 ELSE avg(m.used) > @threshold::float8 END;

-- name: EgressByPerson :many
-- GB to and from the outside by person, with the igloo that moved the most.
-- @hours is the window in hours, as what is normal is per hour.
WITH p AS (SELECT @threshold::float8 AS threshold, @factor::float8 AS factor, @hours::float8 AS hours, @floor::float8 AS floor), w AS (
    SELECT e.user_id, e.igloo_id, sum(e.bytes_up + e.bytes_down)::float8 / 1073741824 AS gb, max(e.minute) AS last
    FROM egress_usage e WHERE e.minute > @since GROUP BY 1, 2
), t AS (
    SELECT w.user_id, (array_agg(w.igloo_id ORDER BY w.gb DESC))[1] AS igloo_id, sum(w.gb) AS gb, max(w.last) AS last FROM w GROUP BY 1
)
SELECT t.user_id, t.igloo_id::uuid AS igloo_id, t.gb::float8 AS value, t.last::timestamptz AS last, coalesce(b.p95, 0)::float8 AS baseline
FROM p CROSS JOIN t LEFT JOIN baselines b ON b.signal = 'egress_bytes' AND b.subject = t.user_id::text
WHERE t.gb > p.threshold OR (p.factor > 0 AND t.gb > p.factor * p.hours * greatest(b.p95, p.floor) AND b.p95 IS NOT NULL);

-- name: EgressDenied :many
SELECT d.igloo_id, d.user_id, sum(d.count)::float8 AS value, max(d.minute)::timestamptz AS last
FROM egress_decisions d WHERE d.minute > @since AND d.reason <> '' GROUP BY 1, 2 HAVING sum(d.count) > @threshold::float8;

-- name: EgressToHosts :many
-- Igloos that asked for one of the hosts, allowed or not.
SELECT d.igloo_id, d.user_id, sum(d.count)::float8 AS value, max(d.minute)::timestamptz AS last
FROM egress_decisions d
WHERE d.minute > @since AND (d.host = ANY(@hosts::text[]) OR EXISTS (SELECT 1 FROM unnest(@suffixes::text[]) AS s WHERE right(d.host, length(s)) = s))
GROUP BY 1, 2 HAVING sum(d.count) > @threshold::float8;

-- name: DataByPerson :many
-- GB by person and data source. Its rows are whole hours, so an hour the
-- window only partly covers counts for that part.
WITH p AS (
    SELECT @now::timestamptz AS now, @since::timestamptz AS since, @threshold::float8 AS threshold, @factor::float8 AS factor, @hours::float8 AS hours, @floor::float8 AS floor
), w AS (
    SELECT d.user_id, d.source_id, d.igloo_id, d.updated_at, (d.bytes_up + d.bytes_down)::float8 / 1073741824
               * greatest(0, extract(epoch FROM least(d.hour + interval '1 hour', p.now) - greatest(d.hour, p.since)))
               / greatest(1, extract(epoch FROM least(d.hour + interval '1 hour', p.now) - d.hour)) AS gb
    FROM p CROSS JOIN data_usage d JOIN data_sources s ON s.id = d.source_id
    WHERE d.hour > p.since - interval '1 hour' AND s.classification = ANY(@classifications::text[])
), t AS (
    SELECT w.user_id, w.source_id, (array_agg(w.igloo_id ORDER BY w.gb DESC))[1] AS igloo_id, sum(w.gb) AS gb, max(w.updated_at) AS last FROM w GROUP BY 1, 2
)
SELECT t.user_id, t.source_id, s.name AS source_name, t.igloo_id::uuid AS igloo_id, t.gb::float8 AS value, t.last::timestamptz AS last, coalesce(b.p95, 0)::float8 AS baseline
FROM p CROSS JOIN t JOIN data_sources s ON s.id = t.source_id
LEFT JOIN baselines b ON b.signal = 'data_bytes' AND b.subject = t.user_id::text || '/' || t.source_id::text
WHERE t.gb > p.threshold OR (p.factor > 0 AND t.gb > p.factor * p.hours * greatest(b.p95, p.floor) AND b.p95 IS NOT NULL);

-- name: DataCredentialBursts :many
SELECT c.igloo_id, c.user_id, count(*)::float8 AS value, max(c.issued_at)::timestamptz AS last
FROM data_credential_issues c WHERE c.issued_at > @since GROUP BY 1, 2 HAVING count(*) > @threshold::float8;

-- name: GitCredentialBursts :many
SELECT c.igloo_id, i.owner_id AS user_id, count(*)::float8 AS value, max(c.issued_at)::timestamptz AS last
FROM git_credential_issues c JOIN igloos i ON i.id = c.igloo_id WHERE c.issued_at > @since GROUP BY 1, 2 HAVING count(*) > @threshold::float8;

-- name: SiteTraffic :many
-- Sites with a multiple of their usual requests, or too many 5xx answers.
WITH p AS (
    SELECT @now::timestamptz AS now, @since::timestamptz AS since, @threshold::float8 AS threshold, @hours::float8 AS hours, @floor::float8 AS floor,
           @error_percent::float8 AS error_percent, @min_requests::float8 AS min_requests
), w AS (
    SELECT h.site_id, h.updated_at, h.requests, h.errors, greatest(0, extract(epoch FROM least(h.hour + interval '1 hour', p.now) - greatest(h.hour, p.since)))
               / greatest(1, extract(epoch FROM least(h.hour + interval '1 hour', p.now) - h.hour)) AS part
    FROM p CROSS JOIN site_request_hours h WHERE h.hour > p.since - interval '1 hour'
), t AS (
    SELECT w.site_id, sum(w.requests * w.part) AS requests, sum(w.errors * w.part) AS errors, max(w.updated_at) AS last FROM w GROUP BY 1
)
SELECT s.id AS site_id, s.name AS site_name, s.igloo_id, s.owner_id AS user_id, t.requests::float8 AS value, t.errors::float8 AS errors, t.last::timestamptz AS last, coalesce(b.p95, 0)::float8 AS baseline
FROM p CROSS JOIN t JOIN sites s ON s.id = t.site_id LEFT JOIN baselines b ON b.signal = 'site_traffic' AND b.subject = s.id::text
WHERE (b.p95 IS NOT NULL AND t.requests > p.threshold * p.hours * greatest(b.p95, p.floor))
   OR (p.error_percent > 0 AND t.requests >= p.min_requests AND 100 * t.errors > p.error_percent * t.requests);

-- name: BarrierAttempts :many
SELECT e.actor_id AS user_id, count(*)::float8 AS value, max(e.created_at)::timestamptz AS last
FROM barrier_events e WHERE e.created_at > @since AND e.actor_id IS NOT NULL GROUP BY 1 HAVING count(*) > @threshold::float8;

-- name: BackupGaps :many
WITH p AS (SELECT @now::timestamptz AS now, @threshold::float8 AS threshold)
SELECT i.id AS igloo_id, i.owner_id AS user_id, (date_part('epoch', p.now - i.backup_gap_since) / 3600)::float8 AS value
FROM p CROSS JOIN igloos i WHERE date_part('epoch', p.now - i.backup_gap_since) > 3600 * p.threshold AND i.status NOT IN ('creating', 'deleting', 'archived');

-- name: FailedSignIns :many
-- By person where the attempt named one, else by where it came from.
SELECT e.user_id, (CASE WHEN e.user_id IS NULL THEN e.network ELSE '' END)::text AS network, max(e.country)::text AS country, count(*)::float8 AS value, max(e.at)::timestamptz AS last
FROM sign_in_events e WHERE e.at > @since AND e.outcome <> 'success' GROUP BY 1, 2 HAVING count(*) > @threshold::float8;

-- name: NewSignInPlaces :many
-- People who signed in from a country, or without one an address range, that
-- none of their earlier sign-ins came from. A first sign-in is not news.
SELECT DISTINCT ON (e.user_id) e.user_id, e.network, e.country, e.at AS last
FROM sign_in_events e
WHERE e.at > @since AND e.outcome = 'success' AND e.user_id IS NOT NULL
  AND EXISTS (SELECT 1 FROM sign_in_events p WHERE p.user_id = e.user_id AND p.outcome = 'success' AND p.at < e.at)
  AND NOT EXISTS (SELECT 1 FROM sign_in_events p WHERE p.user_id = e.user_id AND p.outcome = 'success' AND p.at < e.at
                  AND CASE WHEN e.country <> '' AND p.country <> '' THEN p.country = e.country ELSE p.network = e.network END)
ORDER BY e.user_id, e.at DESC;

-- name: DownloadPressure :many
SELECT r.requester_id AS user_id, ((array_agg(r.igloo_id ORDER BY r.created_at DESC))[1])::uuid AS igloo_id, count(*)::float8 AS value,
       (count(*) FILTER (WHERE h.hit))::int AS hits, max(r.created_at)::timestamptz AS last
FROM download_requests r CROSS JOIN LATERAL (
    SELECT EXISTS (SELECT 1 FROM jsonb_array_elements(CASE jsonb_typeof(r.checks->'findings') WHEN 'array' THEN r.checks->'findings' ELSE '[]' END) AS f
                   WHERE f->>'rule' = ANY(@rules::text[])) AS hit) h
WHERE r.created_at > @since AND r.kind <> 'duplicate' GROUP BY 1 HAVING count(*) > @threshold::float8 OR bool_or(h.hit);

-- name: SecretScanBlocks :many
-- A hook that stops a commit reports each secret it found, as <run>-<number>.
SELECT e.igloo_id, i.owner_id AS user_id, count(DISTINCT regexp_replace(e.event_id, '-[0-9]+$', ''))::float8 AS value, max(e.seen_at)::timestamptz AS last
FROM secret_scan_events e JOIN igloos i ON i.id = e.igloo_id WHERE e.seen_at > @since AND e.blocked GROUP BY 1, 2
HAVING count(DISTINCT regexp_replace(e.event_id, '-[0-9]+$', '')) > @threshold::float8;

-- name: SuspiciousCommands :many
-- Commands that hold a keyword. The keywords come as expressions for a
-- command in lower case, with one space for each run of them and none around
-- a pipe.
WITH c AS (
    SELECT e.id, e.igloo_id, coalesce(e.session_user_id, e.user_id)::uuid AS user_id, e.received_at, regexp_replace(regexp_replace(lower(e.command), '\s+', ' ', 'g'), ' ?\| ?', '|', 'g') AS command
    FROM command_events e WHERE e.received_at > @since
)
SELECT c.igloo_id, c.user_id, count(DISTINCT c.id)::float8 AS value, max(c.received_at)::timestamptz AS last, array_agg(DISTINCT k)::text[] AS keywords
FROM c JOIN unnest(@keywords::text[]) AS k ON c.command ~ k
GROUP BY 1, 2 HAVING count(DISTINCT c.id) > @threshold::float8;

-- name: LongJobs :many
WITH p AS (SELECT @now::timestamptz AS now, @threshold::float8 AS threshold)
SELECT r.id AS run_id, j.name AS job_name, r.igloo_id, r.owner_id AS user_id, (date_part('epoch', p.now - r.started_at) / 3600)::float8 AS value
FROM p CROSS JOIN job_runs r JOIN jobs j ON j.id = r.job_id
WHERE r.ended_at IS NULL AND date_part('epoch', p.now - r.started_at) > 3600 * p.threshold;

-- name: NightWork :many
-- People active in the hours of the rule, in the zone the firm reads times
-- in, who in the days before were never active in them. Someone with too few
-- days to know by is left out. An hour is in the rule's when it is less far
-- from their start than their end is, going round midnight.
WITH p AS (
    SELECT @zone::text AS zone, @from_hour::int AS from_hour, @to_hour::int AS to_hour, @since::timestamptz AS since, @min_days::int AS min_days, @threshold::float8 AS threshold
), n AS (
    SELECT h.user_id, min(h.hour) AS first, max(h.hour) AS last, count(*)::float8 AS value
    FROM p CROSS JOIN active_hours h
    WHERE h.hour > p.since - interval '1 hour' AND (date_part('hour', h.hour AT TIME ZONE p.zone)::int - p.from_hour + 24) % 24 < (p.to_hour - p.from_hour + 24) % 24
    GROUP BY h.user_id, p.threshold HAVING count(*) > p.threshold
)
SELECT n.user_id, n.last::timestamptz AS last, n.value::float8 AS value
FROM p CROSS JOIN n CROSS JOIN LATERAL (
    SELECT count(DISTINCT (h.hour AT TIME ZONE p.zone)::date) AS days, count(*) FILTER (WHERE (date_part('hour', h.hour AT TIME ZONE p.zone)::int - p.from_hour + 24) % 24 < (p.to_hour - p.from_hour + 24) % 24) AS nights
    FROM active_hours h WHERE h.user_id = n.user_id AND h.hour < n.first - interval '12 hours') b
WHERE b.days >= p.min_days AND b.nights = 0;

-- name: RecordSignIn :exec
INSERT INTO sign_in_events (at, user_id, provider, outcome, network, country) VALUES (@at, @user_id, @provider, @outcome, @network, @country);

-- name: PruneSignals :exec
WITH s AS (DELETE FROM sign_in_events WHERE at < @sign_ins_before)
DELETE FROM active_hours WHERE hour < @hours_before;

-- name: ComputeBaselines :exec
-- What is normal: the 95th percentile over the hours that had any, for those
-- with enough days of them. The current hour is not over yet.
WITH hours AS (
    SELECT 'egress_bytes' AS signal, x.user_id::text AS subject, x.hour, sum(x.bytes)::float8 / 1073741824 AS value
    FROM (SELECT e.user_id, date_trunc('hour', e.minute) AS hour, e.bytes_up + e.bytes_down AS bytes FROM egress_usage e WHERE e.minute >= @since
          UNION ALL SELECT h.user_id, h.hour, h.bytes_up + h.bytes_down FROM egress_usage_hours h WHERE h.hour >= @since) x
    GROUP BY 2, 3
    UNION ALL
    SELECT 'data_bytes', d.user_id::text || '/' || d.source_id::text, d.hour, sum(d.bytes_up + d.bytes_down)::float8 / 1073741824
    FROM data_usage d WHERE d.hour >= @since GROUP BY 2, 3
    UNION ALL
    SELECT 'site_traffic', r.site_id::text, r.hour, r.requests::float8 FROM site_request_hours r WHERE r.hour >= @sites_since
), fresh AS (
    INSERT INTO baselines (signal, subject, p95, days, computed_at)
    SELECT signal, subject, percentile_cont(0.95) WITHIN GROUP (ORDER BY value), count(DISTINCT hour::date), @now
    FROM hours WHERE value > 0 AND hour < date_trunc('hour', @now::timestamptz)
    GROUP BY signal, subject HAVING count(DISTINCT hour::date) >= @min_days::int
    ON CONFLICT (signal, subject) DO UPDATE SET p95 = excluded.p95, days = excluded.days, computed_at = excluded.computed_at
    RETURNING signal, subject
)
DELETE FROM baselines b WHERE NOT EXISTS (SELECT 1 FROM fresh f WHERE f.signal = b.signal AND f.subject = b.subject);

-- name: AlertSeries :many
-- The numbers behind an alert, in equal steps (spec §17.3).
WITH p AS (
    SELECT @signal::text AS signal, sqlc.narg('user_id')::uuid AS user_id, sqlc.narg('igloo_id')::uuid AS igloo_id, sqlc.narg('thing_id')::uuid AS thing_id,
           @since::timestamptz AS since, make_interval(mins => @step_minutes::int) AS step
), e AS (
    SELECT s.minute AS at, (CASE p.signal WHEN 'cpu' THEN 100 * s.cpu_used / nullif(s.cores, 0) WHEN 'memory' THEN 100.0 * s.memory_used_mb / nullif(s.memory_mb, 0) ELSE s.gpu_used END)::float8 AS value
    FROM p JOIN usage_samples s ON p.signal IN ('cpu', 'memory', 'gpu_idle') AND s.igloo_id = p.igloo_id AND s.minute > p.since AND s.running
    UNION ALL SELECT x.minute, (x.bytes_up + x.bytes_down)::float8 / 1073741824 FROM p JOIN egress_usage x ON p.signal = 'egress_bytes' AND x.user_id = p.user_id AND x.minute > p.since
    UNION ALL SELECT x.minute, x.count::float8 FROM p JOIN egress_decisions x ON p.signal IN ('egress_denied', 'egress_host') AND x.igloo_id = p.igloo_id AND x.minute > p.since AND (p.signal = 'egress_host' OR x.reason <> '')
    UNION ALL SELECT x.hour, (x.bytes_up + x.bytes_down)::float8 / 1073741824 FROM p JOIN data_usage x ON p.signal = 'data_bytes' AND x.user_id = p.user_id AND x.source_id = p.thing_id AND x.hour > p.since
    UNION ALL SELECT x.issued_at, 1 FROM p JOIN data_credential_issues x ON p.signal = 'data_credentials' AND x.igloo_id = p.igloo_id AND x.issued_at > p.since
    UNION ALL SELECT x.issued_at, 1 FROM p JOIN git_credential_issues x ON p.signal = 'git_credentials' AND x.igloo_id = p.igloo_id AND x.issued_at > p.since
    UNION ALL SELECT x.hour, x.requests::float8 FROM p JOIN site_request_hours x ON p.signal = 'site_traffic' AND x.site_id = p.thing_id AND x.hour > p.since
    UNION ALL SELECT x.created_at, 1 FROM p JOIN barrier_events x ON p.signal = 'barrier_attempts' AND x.actor_id = p.user_id AND x.created_at > p.since
    UNION ALL SELECT x.created_at, 1 FROM p JOIN download_requests x ON p.signal = 'downloads' AND x.requester_id = p.user_id AND x.kind <> 'duplicate' AND x.created_at > p.since
    UNION ALL SELECT min(x.seen_at), 1 FROM p JOIN secret_scan_events x ON p.signal = 'secret_scan' AND x.igloo_id = p.igloo_id AND x.blocked AND x.seen_at > p.since GROUP BY regexp_replace(x.event_id, '-[0-9]+$', '')
)
SELECT date_bin(p.step, e.at, p.since)::timestamptz AS at, (CASE WHEN p.signal IN ('cpu', 'memory', 'gpu_idle') THEN avg(e.value) ELSE sum(e.value) END)::float8 AS value
FROM p CROSS JOIN e WHERE e.value IS NOT NULL GROUP BY 1, p.signal ORDER BY 1;

-- name: AlertLines :many
-- What was recorded behind an alert, at most ten lines (spec §17.3). Hosts and counts, never a command line: only command auditors read those.
WITH p AS (
    SELECT @signal::text AS signal, sqlc.narg('user_id')::uuid AS user_id, sqlc.narg('igloo_id')::uuid AS igloo_id, @network::text AS network, @since::timestamptz AS since
), e AS (
    SELECT max(d.minute) AS at, sum(d.count) AS n, d.host || ':' || d.port AS what, CASE WHEN d.reason = '' THEN 'allowed' ELSE d.reason END AS outcome
    FROM p JOIN egress_decisions d ON p.signal IN ('egress_denied', 'egress_host') AND d.igloo_id = p.igloo_id AND d.minute > p.since
        AND (p.signal = 'egress_denied' AND d.reason <> '' OR p.signal = 'egress_host' AND (d.host = ANY(@hosts::text[]) OR EXISTS (SELECT 1 FROM unnest(@suffixes::text[]) AS s WHERE right(d.host, length(s)) = s)))
    GROUP BY 3, 4
    UNION ALL SELECT max(x.minute), ceil(sum(x.bytes_up + x.bytes_down) / 1048576), x.host, 'mb' FROM p JOIN egress_usage x ON p.signal = 'egress_bytes' AND x.user_id = p.user_id AND x.minute > p.since GROUP BY 3
    UNION ALL SELECT max(c.issued_at), count(*), s.name, c.purpose FROM p JOIN data_credential_issues c ON p.signal = 'data_credentials' AND c.igloo_id = p.igloo_id AND c.issued_at > p.since JOIN data_sources s ON s.id = c.source_id GROUP BY 3, 4
    UNION ALL SELECT max(b.created_at), count(*), b.purpose, '' FROM p JOIN barrier_events b ON p.signal = 'barrier_attempts' AND b.actor_id = p.user_id AND b.created_at > p.since GROUP BY 3
    UNION ALL SELECT max(g.at), count(*), g.network || CASE WHEN g.country = '' THEN '' ELSE ' (' || g.country || ')' END, g.provider || ' ' || g.outcome FROM p JOIN sign_in_events g ON p.signal = 'sign_ins' AND g.at > p.since
        AND CASE WHEN p.user_id IS NULL THEN g.user_id IS NULL AND g.network = p.network ELSE g.user_id = p.user_id END GROUP BY 3, 4
)
SELECT e.at::timestamptz AS at, e.n::bigint AS n, e.what::text AS what, e.outcome::text AS outcome FROM e ORDER BY e.n DESC, e.at DESC LIMIT 10;

-- name: LatestAlert :one
SELECT * FROM alerts WHERE rule_id = @rule_id AND subject_key = @subject_key ORDER BY first_at DESC LIMIT 1 FOR UPDATE;

-- name: InsertAlert :one
-- Someone erased since is nobody, as after an erasure.
INSERT INTO alerts (rule_id, rule_name, severity, user_id, igloo_id, subject_key, subject_json, evidence_json, evidence_at, status_at, first_at, last_at, actions_json, webhook_due_at)
VALUES (@rule_id, @rule_name, @severity, (SELECT u.id FROM users u WHERE u.id = @user_id), @igloo_id, @subject_key, @subject_json, @evidence_json, @evidence_at, @at, @at, @at, @actions_json, @webhook_due_at)
RETURNING *;

-- name: MergeAlert :exec
UPDATE alerts SET count = count + 1, last_at = @at, evidence_at = @evidence_at, evidence_json = @evidence_json, actions_json = @actions_json WHERE id = @id;

-- name: AlertsWaitingToAct :many
SELECT id, rule_id, subject_key, actions_json FROM alerts WHERE actions_json @> '[{"status": "waiting"}]';

-- name: SetAlertAction :exec
-- Moves one action on from any of some statuses, leaving the others as they
-- are now.
UPDATE alerts SET actions_json = (
    SELECT coalesce(jsonb_agg(CASE WHEN x.a->>'action' = @action::text AND x.a->>'status' = ANY(@was::text[]) THEN @becomes::jsonb ELSE x.a END ORDER BY x.n), '[]')
    FROM jsonb_array_elements(actions_json) WITH ORDINALITY AS x(a, n))
WHERE id = @id;

-- name: ActionPending :one
SELECT EXISTS (SELECT 1 FROM alerts a, jsonb_array_elements(a.actions_json) AS x WHERE a.id = @id AND x->>'action' = @action::text AND x->>'status' = 'pending');

-- name: EndActing :exec
-- What is left to do is not tried before @until.
UPDATE alerts SET acting_until = sqlc.narg('until') WHERE id = @id;

-- name: IglooNameByID :one
SELECT name FROM igloos WHERE id = @id;

-- name: ClaimAlertToAct :one
-- The next alert with something to do, for one server at a time.
UPDATE alerts SET acting_until = @until WHERE id = (
    SELECT a.id FROM alerts a WHERE a.actions_json @> '[{"status": "pending"}]' AND (a.acting_until IS NULL OR a.acting_until < @now) ORDER BY a.first_at LIMIT 1 FOR UPDATE SKIP LOCKED)
RETURNING *;

-- name: AlertsToTell :many
SELECT * FROM alerts WHERE told_at IS NULL ORDER BY first_at LIMIT 50;

-- name: MarkAlertTold :exec
UPDATE alerts SET told_at = @at WHERE id = @id;

-- name: ClaimAlertWebhooks :many
-- Alerts due for the webhook, each put off to its next try before it is sent,
-- so that no other server sends it now. The last try has no next one.
WITH p AS (SELECT @now::timestamptz AS now, @max_tries::integer AS most)
UPDATE alerts SET webhook_tries = webhook_tries + 1,
    webhook_due_at = CASE WHEN webhook_tries + 1 < p.most THEN p.now + make_interval(mins => least(power(2, webhook_tries), 60)::integer) END
FROM p WHERE id IN (SELECT a.id FROM alerts a, p AS q WHERE a.webhook_due_at <= q.now ORDER BY a.webhook_due_at LIMIT 20 FOR UPDATE OF a SKIP LOCKED)
RETURNING alerts.*;

-- name: AlertWebhookSent :exec
UPDATE alerts SET webhook_due_at = NULL WHERE id = @id;

-- name: DropAlertWebhooks :exec
UPDATE alerts SET webhook_due_at = NULL WHERE webhook_due_at IS NOT NULL;

-- name: PersonName :one
SELECT display_name FROM users WHERE id = @id;

-- name: PurgeAlerts :execrows
DELETE FROM alerts WHERE id IN (
    SELECT a.id FROM alerts a
    WHERE a.last_at < @before AND a.status IN ('resolved', 'false_positive')
      AND NOT EXISTS (SELECT 1 FROM igloos h WHERE h.legal_hold AND (h.id = a.igloo_id OR h.owner_id = a.user_id))
    LIMIT @max_rows);

-- name: ListAlerts :many
-- The alerts a viewer may see (alert_shown), newest first, before another
-- alert. With id, that one alone.
SELECT sqlc.embed(a), coalesce(p.display_name, '')::text AS person, coalesce(h.display_name, '')::text AS assignee, coalesce(b.display_name, '')::text AS status_by_name,
    coalesce(i.name, '')::text AS igloo_name, coalesce(i.status, '')::text AS igloo_status, coalesce(g.name, '')::text AS team
FROM alerts a
LEFT JOIN users p ON p.id = a.user_id
LEFT JOIN users h ON h.id = a.assignee_id
LEFT JOIN users b ON b.id = a.status_by
LEFT JOIN igloos i ON i.id = a.igloo_id
LEFT JOIN groups g ON g.id = (a.subject_json ->> 'group_id')::uuid
WHERE alert_shown(a.user_id, a.igloo_id, a.subject_json, @viewer::uuid, @everywhere::bool, @cost_centres::text[], @groups::uuid[], @barred::uuid[], @opened::uuid[])
  AND (sqlc.narg(id)::uuid IS NULL OR a.id = sqlc.narg(id))
  AND (cardinality(@statuses::text[]) = 0 OR a.status = ANY(@statuses::text[]))
  AND (cardinality(@severities::text[]) = 0 OR a.severity = ANY(@severities::text[]))
  AND (sqlc.narg(rule_id)::text IS NULL OR a.rule_id = sqlc.narg(rule_id))
  AND (sqlc.narg(user_id)::uuid IS NULL OR a.user_id = sqlc.narg(user_id))
  AND (sqlc.narg(igloo_id)::uuid IS NULL OR a.igloo_id = sqlc.narg(igloo_id))
  AND (sqlc.narg(assignee_id)::uuid IS NULL OR a.assignee_id = sqlc.narg(assignee_id))
  AND (sqlc.narg(before)::uuid IS NULL OR (a.first_at, a.id) < (SELECT c.first_at, c.id FROM alerts c WHERE c.id = sqlc.narg(before)))
ORDER BY a.first_at DESC, a.id DESC
LIMIT @max_rows;

-- name: OpenAlertCounts :many
-- How many alerts a viewer may see are not closed yet, by igloo and severity.
SELECT a.igloo_id, a.severity, count(*)::int AS n FROM alerts a
WHERE a.status IN ('open', 'acknowledged')
  AND alert_shown(a.user_id, a.igloo_id, a.subject_json, @viewer::uuid, @everywhere::bool, @cost_centres::text[], @groups::uuid[], @barred::uuid[], @opened::uuid[])
GROUP BY a.igloo_id, a.severity;

-- name: AlertEvidence :one
-- An igloo's alerts, for its forensic bundle (spec §15.2).
SELECT coalesce(jsonb_agg(jsonb_build_object('id', a.id, 'rule_id', a.rule_id, 'rule', a.rule_name, 'severity', a.severity, 'user_id', a.user_id,
    'first_at', a.first_at, 'last_at', a.last_at, 'count', a.count, 'status', a.status, 'status_at', a.status_at, 'status_by', a.status_by, 'assignee_id', a.assignee_id,
    'note', a.resolution_note, 'evidence', a.evidence_json, 'actions', a.actions_json) ORDER BY a.first_at, a.id), '[]')::jsonb AS evidence
FROM alerts a WHERE a.igloo_id = @igloo_id;

-- name: AlertOnTimeline :exec
-- Shows an alert its owner was told of among the igloo's events (spec §19.3).
INSERT INTO igloo_events (igloo_id, kind, data_json) SELECT i.id, 'alert.raised', @data_json FROM igloos i WHERE i.id = @igloo_id;

-- name: AlertForChange :one
SELECT * FROM alerts WHERE id = @id FOR UPDATE;

-- name: SetAlertStatus :exec
UPDATE alerts SET status = @status, status_at = @at, status_by = @by, resolution_note = @note, actions_json = @actions_json WHERE id = @id;

-- name: SetAlertAssignee :exec
UPDATE alerts SET assignee_id = sqlc.narg('assignee_id') WHERE id = @id;
