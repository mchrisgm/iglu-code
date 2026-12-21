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
