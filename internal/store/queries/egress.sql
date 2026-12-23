-- name: EgressSets :many
SELECT s.*, coalesce(u.display_name, '')::text AS owner_name
FROM egress_sets s LEFT JOIN users u ON u.id = s.owner_id ORDER BY lower(s.name);

-- name: EgressSet :one
SELECT s.*, coalesce(u.display_name, '')::text AS owner_name
FROM egress_sets s LEFT JOIN users u ON u.id = s.owner_id WHERE s.id = @id;

-- name: InsertEgressSet :one
INSERT INTO egress_sets (id, name, description, domains, owner_id, review_due_at)
VALUES (@id, @name, @description, @domains, @owner_id, @review_due_at)
RETURNING id;

-- name: UpdateEgressSet :one
-- Changes a set only at the version the caller read.
UPDATE egress_sets SET name = @name, description = @description, domains = @domains, owner_id = @owner_id,
    review_due_at = @review_due_at, version = version + 1, updated_at = now()
WHERE id = @id AND version = @version
RETURNING id;

-- name: DeleteEgressSet :execrows
-- Deletes a set only while no policy and no igloo names it.
DELETE FROM egress_sets s WHERE s.id = @id
  AND NOT EXISTS (SELECT 1 FROM policies p WHERE p.fields->'network.egress_sets' @> to_jsonb(s.id))
  AND NOT EXISTS (SELECT 1 FROM igloos i WHERE i.settings_json->'network.egress_sets' @> to_jsonb(s.id));

-- name: EgressSetDomains :many
-- The domains of the named sets, for the egress proxy.
SELECT DISTINCT unnest(domains)::text FROM egress_sets WHERE id = ANY(@ids::text[]);

-- name: AddEgressUsage :exec
-- Adds a minute's counts; a second flush in the same minute adds to the first.
INSERT INTO egress_usage (igloo_id, user_id, host, minute, connections, bytes_up, bytes_down)
SELECT unnest(@igloo_ids::uuid[]), unnest(@user_ids::uuid[]), unnest(@hosts::text[]), unnest(@minutes::timestamptz[]),
    unnest(@connections::bigint[]), unnest(@bytes_up::bigint[]), unnest(@bytes_down::bigint[])
ON CONFLICT (igloo_id, host, minute) DO UPDATE SET
    connections = egress_usage.connections + excluded.connections,
    bytes_up = egress_usage.bytes_up + excluded.bytes_up,
    bytes_down = egress_usage.bytes_down + excluded.bytes_down;

-- name: EgressUsageOf :many
-- One igloo's allowed egress by host and minute, oldest first, for a
-- forensic bundle. What the purge rolled up is per hour, mostly without hosts.
SELECT host, minute, connections, bytes_up, bytes_down, false AS hourly FROM egress_usage u WHERE u.igloo_id = @igloo_id
UNION ALL SELECT host, hour, connections, bytes_up, bytes_down, true FROM egress_usage_hours h WHERE h.igloo_id = @igloo_id
ORDER BY minute, host;

-- name: AddEgressDecisions :exec
-- Adds a minute's decisions; a second flush in the same minute adds to the first.
INSERT INTO egress_decisions (igloo_id, user_id, host, port, reason, minute, count)
SELECT unnest(@igloo_ids::uuid[]), unnest(@user_ids::uuid[]), unnest(@hosts::text[]), unnest(@ports::int[]),
    unnest(@reasons::text[]), unnest(@minutes::timestamptz[]), unnest(@counts::bigint[])
ON CONFLICT (igloo_id, host, port, reason, minute) DO UPDATE SET count = egress_decisions.count + excluded.count;

-- name: EgressDenialsOf :many
-- What the proxy refused an igloo lately, newest first.
SELECT host, port, reason, minute, count FROM egress_decisions WHERE igloo_id = @igloo_id AND reason <> '' ORDER BY minute DESC, host LIMIT @most;

-- name: EgressDecisionsOf :many
-- One igloo's connection log, oldest first, for a forensic bundle.
SELECT host, port, reason, minute, count FROM egress_decisions WHERE igloo_id = @igloo_id ORDER BY minute, host, port, reason;
