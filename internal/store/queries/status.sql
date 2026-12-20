-- name: StatusOverrides :many
-- Overrides in force for the status page (spec §19.6).
SELECT component, state, message, expires_at FROM status_overrides
WHERE expires_at IS NULL OR expires_at > now()
ORDER BY component;

-- name: SetStatusOverride :exec
INSERT INTO status_overrides (component, state, message, expires_at, set_by)
VALUES (@component, @state, @message, sqlc.narg(expires_at), @set_by)
ON CONFLICT (component) DO UPDATE SET state = EXCLUDED.state, message = EXCLUDED.message,
    expires_at = EXCLUDED.expires_at, set_by = EXCLUDED.set_by, set_at = now();

-- name: ClearStatusOverride :execrows
DELETE FROM status_overrides WHERE component = @component;

-- name: StatusIncidentsSince :many
-- Incidents and maintenance that are open, upcoming, or ended after a time,
-- newest start first.
SELECT id, kind, title, body, components, impact, starts_at, ends_at, resolved_at, created_at, updated_at, version
FROM status_incidents
WHERE resolved_at IS NULL OR resolved_at >= @since::timestamptz
ORDER BY starts_at DESC, id;

-- name: StatusIncident :one
SELECT id, kind, title, body, components, impact, starts_at, ends_at, resolved_at, created_at, updated_at, version
FROM status_incidents WHERE id = @id;

-- name: StatusIncidentUpdates :many
SELECT incident_id, body, created_at FROM status_incident_updates
WHERE incident_id = ANY(@ids::uuid[])
ORDER BY created_at, id;

-- name: InsertStatusIncident :one
INSERT INTO status_incidents (kind, title, body, components, impact, starts_at, ends_at, created_by)
VALUES (@kind, @title, @body, @components, @impact, @starts_at, sqlc.narg(ends_at), sqlc.narg(created_by))
RETURNING id;

-- name: UpdateStatusIncident :execrows
-- Changes an incident if it is still at the version the caller read.
UPDATE status_incidents SET title = @title, body = @body, components = @components, impact = @impact,
    starts_at = @starts_at, ends_at = sqlc.narg(ends_at), resolved_at = sqlc.narg(resolved_at),
    updated_at = now(), version = version + 1
WHERE id = @id AND version = @read_version;

-- name: InsertStatusIncidentUpdate :exec
INSERT INTO status_incident_updates (incident_id, body, created_by) VALUES (@incident_id, @body, sqlc.narg(created_by));

-- name: AddStatusMinute :exec
-- One measured minute for each component (spec §19.6).
INSERT INTO status_days (day, component, name, minutes, degraded, outage, maintenance)
SELECT @day::date, c, n, 1, (s = 'degraded')::int, (s = 'outage')::int, (s = 'maintenance')::int
FROM (SELECT unnest(@components::text[]) AS c, unnest(@names::text[]) AS n, unnest(@states::text[]) AS s) AS t
ON CONFLICT (day, component) DO UPDATE SET name = EXCLUDED.name,
    minutes = status_days.minutes + 1,
    degraded = status_days.degraded + EXCLUDED.degraded,
    outage = status_days.outage + EXCLUDED.outage,
    maintenance = status_days.maintenance + EXCLUDED.maintenance;

-- name: StatusDaysSince :many
SELECT day, component, name, minutes, degraded, outage, maintenance FROM status_days
WHERE day >= @since::date ORDER BY component, day;

-- name: FirstStatusDay :one
SELECT coalesce(min(day), current_date)::date FROM status_days;

-- name: DeleteStatusDaysBefore :execrows
DELETE FROM status_days WHERE day < @before::date;
