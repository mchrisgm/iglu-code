-- name: TicketIntegrations :many
SELECT * FROM ticket_integrations ORDER BY lower(name);

-- name: TicketIntegration :one
SELECT * FROM ticket_integrations WHERE id = @id;

-- name: InsertTicketIntegration :exec
INSERT INTO ticket_integrations (id, name, provider, base_url, auth, username, cloud_id, secret_ref, webhook_secret_ref, webhook_ips, enabled)
VALUES (@id, @name, @provider, @base_url, @auth, @username, @cloud_id, @secret_ref, @webhook_secret_ref, @webhook_ips, @enabled);

-- name: UpdateTicketIntegration :execrows
-- Changes a connection only at the version the caller read. Its provider
-- stays: the tickets it made are of that provider.
UPDATE ticket_integrations SET name = @name, base_url = @base_url, auth = @auth, username = @username, cloud_id = @cloud_id,
    secret_ref = @secret_ref, webhook_secret_ref = @webhook_secret_ref, webhook_ips = @webhook_ips, enabled = @enabled,
    version = version + 1, updated_at = now()
WHERE id = @id AND version = @version;

-- name: TicketMappings :many
SELECT * FROM ticket_mappings ORDER BY kind;

-- name: PutTicketMapping :execrows
-- Writes a mapping at the version the caller read; 0 is one never written.
INSERT INTO ticket_mappings (kind, create_ticket, integration_id, target, category, fields, approval_source, state_field, approved_states, rejected_states, closed_state, close_fields)
SELECT @kind, @create_ticket, @integration_id, @target, @category, @fields, @approval_source, @state_field, @approved_states, @rejected_states, @closed_state, @close_fields
WHERE @version::int = 0 OR EXISTS (SELECT 1 FROM ticket_mappings m WHERE m.kind = @kind)
ON CONFLICT (kind) DO UPDATE SET create_ticket = EXCLUDED.create_ticket, integration_id = EXCLUDED.integration_id, target = EXCLUDED.target,
    category = EXCLUDED.category, fields = EXCLUDED.fields, approval_source = EXCLUDED.approval_source, state_field = EXCLUDED.state_field,
    approved_states = EXCLUDED.approved_states, rejected_states = EXCLUDED.rejected_states, closed_state = EXCLUDED.closed_state,
    close_fields = EXCLUDED.close_fields, version = ticket_mappings.version + 1, updated_at = now()
WHERE ticket_mappings.version = @version::int;
