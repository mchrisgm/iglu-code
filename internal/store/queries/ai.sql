-- name: AIProviders :many
SELECT * FROM ai_providers ORDER BY lower(name);

-- name: AIProvider :one
SELECT * FROM ai_providers WHERE id = @id;

-- name: InsertAIProvider :one
INSERT INTO ai_providers (id, name, description, egress_domains, extension_ids, via_gateway, data_terms_url, enabled)
VALUES (@id, @name, @description, @egress_domains, @extension_ids, @via_gateway, @data_terms_url, @enabled)
RETURNING id;

-- name: UpdateAIProvider :one
-- Changes a provider only at the version the caller read.
UPDATE ai_providers SET name = @name, description = @description, egress_domains = @egress_domains,
    extension_ids = @extension_ids, via_gateway = @via_gateway, data_terms_url = @data_terms_url,
    enabled = @enabled, version = version + 1, updated_at = now()
WHERE id = @id AND version = @version
RETURNING id;

-- name: AIPolicyAcks :many
SELECT provider_id FROM ai_policy_acks WHERE user_id = @user_id;

-- name: AcknowledgeAIPolicy :one
-- Records the first tick only; ticking again changes nothing.
WITH added AS (
    INSERT INTO ai_policy_acks (user_id, provider_id, text) VALUES (@user_id, @provider_id, @text)
    ON CONFLICT DO NOTHING RETURNING 1
)
SELECT EXISTS (SELECT 1 FROM added) AS new;

-- name: AIEgressByDay :many
-- Allowed egress per igloo, host and UTC day since @since to the given hosts
-- and wildcard suffixes (".example.com"), for the owners a role reaches
-- (as RuntimeIgloosAtRisk). The igloo or its owner may be gone since.
-- Older counts are the hourly ones the purge keeps.
WITH e AS (
    SELECT igloo_id, user_id, host, minute AS at, connections, bytes_up, bytes_down FROM egress_usage
    UNION ALL
    SELECT igloo_id, user_id, host, hour AS at, connections, bytes_up, bytes_down FROM egress_usage_hours
)
SELECT e.igloo_id, i.name AS igloo_name, e.user_id AS owner_id, u.display_name AS owner_name, e.host,
       (e.at AT TIME ZONE 'UTC')::date AS day,
       sum(e.connections)::bigint AS connections, sum(e.bytes_up)::bigint AS bytes_up, sum(e.bytes_down)::bigint AS bytes_down
FROM e
LEFT JOIN igloos i ON i.id = e.igloo_id
LEFT JOIN users u ON u.id = e.user_id
WHERE e.at >= @since::timestamptz
  AND (e.host = ANY(@hosts::text[]) OR EXISTS (SELECT 1 FROM unnest(@suffixes::text[]) AS s WHERE right(e.host, length(s)) = s))
  AND (@everywhere::bool OR u.cost_centre = ANY(@cost_centres::text[])
       OR EXISTS (SELECT 1 FROM member_groups_of(u.id) AS m WHERE m = ANY(@groups::uuid[])))
GROUP BY e.igloo_id, i.name, e.user_id, u.display_name, e.host, day
ORDER BY day DESC, e.igloo_id, e.host;
