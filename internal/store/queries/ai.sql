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
