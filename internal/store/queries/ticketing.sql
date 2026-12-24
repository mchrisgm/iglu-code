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

-- name: DropUnmadeTicketLinks :exec
-- Forgets the tickets still to be made in a connection that is off, or that
-- the mapping no longer names. SweepTicketLinks notes them again where the
-- mapping points now.
DELETE FROM ticket_links l WHERE l.ticket_id = '' AND NOT EXISTS (
    SELECT 1 FROM ticket_mappings m JOIN ticket_integrations c ON c.id = m.integration_id AND c.enabled
    WHERE m.kind = l.object_type AND m.create_ticket AND m.integration_id = l.connection_id);

-- name: SweepTicketLinks :exec
-- Notes a ticket to be made for every request of a mapped kind that waits for
-- a decision, or that was decided before this pass could see it.
-- shortcut: it reads every request there is; look at those since the last
-- pass only if that ever takes longer than a fraction of a second.
INSERT INTO ticket_links (object_type, object_id, connection_id, provider)
SELECT r.kind, r.id, c.id, c.provider
FROM ticket_mappings m JOIN ticket_integrations c ON c.id = m.integration_id AND c.enabled JOIN ticket_requests r ON r.kind = m.kind
WHERE m.create_ticket AND (r.open OR r.settled AND r.created_at > greatest(m.updated_at, now() - interval '1 hour'))
ON CONFLICT (object_type, object_id) DO NOTHING;

-- name: WakeTicketLinks :exec
-- Makes the tickets due whose request is over or gone, and that are not being
-- retried.
UPDATE ticket_links l SET next_at = now()
WHERE l.done_at IS NULL AND l.tries = 0 AND l.next_at > now()
  AND NOT EXISTS (SELECT 1 FROM ticket_requests r WHERE r.kind = l.object_type AND r.id = l.object_id AND r.open);

-- name: ClaimTicketLink :one
-- The connection's ticket that has been due longest. It counts as a failed try
-- until the work on it is kept, so that a server that stops in between leaves
-- it to the next.
UPDATE ticket_links SET tries = tries + 1, next_at = @lease::timestamptz
WHERE id = (SELECT l.id FROM ticket_links l WHERE l.connection_id = @connection_id AND l.done_at IS NULL AND l.next_at <= @now
            ORDER BY l.next_at FOR UPDATE SKIP LOCKED LIMIT 1)
RETURNING *;

-- name: SaveTicketLink :exec
UPDATE ticket_links SET target = @target, ticket_id = @ticket_id, number = @number, url = @url, state = @state, synced_at = @synced_at,
    attached = @attached, comment = @comment, closing = @closing, decision = @decision, decider_id = @decider_id, decided_by = @decided_by, refused = @refused, problem = @problem,
    tries = @tries, next_at = @next_at, last_error = @last_error, done_at = @done_at
WHERE id = @id;

-- name: DropTicketLink :exec
-- Forgets a ticket that was never made, for a request that no longer needs one
-- from this connection.
DELETE FROM ticket_links WHERE id = @id AND ticket_id = '';

-- name: TicketRequest :one
SELECT r.*, u.display_name AS requester_name,
    coalesce((SELECT i.login FROM identities i WHERE i.user_id = u.id AND i.provider = (SELECT company_provider()) ORDER BY i.linked_at LIMIT 1), nullif(u.email, ''), '')::text AS requester_upn
FROM ticket_requests r LEFT JOIN users u ON u.id = r.requester_id
WHERE r.kind = @kind AND r.id = @id;

-- name: TicketsOf :many
-- The tickets of these requests of a kind, those still to be noted as well.
-- decides says that only the ticket decides: Iglu does again once it took the
-- ticket's decision, as a transfer can fail after it.
SELECT i.id::uuid AS object_id, coalesce(l.provider, c.provider, '')::text AS provider, coalesce(l.number, '')::text AS number,
    coalesce(l.url, '')::text AS url, coalesce(l.state, '')::text AS state, l.synced_at, coalesce(l.decision, '')::text AS decision,
    coalesce(u.display_name, l.decided_by, '')::text AS decided_by, coalesce(l.problem, '')::text AS problem,
    coalesce(m.create_ticket AND c.enabled AND m.approval_source = 'ticket' AND (l.id IS NULL OR l.connection_id = m.integration_id AND l.done_at IS NULL AND l.decision = ''), false)::boolean AS decides
FROM unnest(@ids::uuid[]) AS i(id)
LEFT JOIN ticket_links l ON l.object_type = @kind AND l.object_id = i.id
LEFT JOIN users u ON u.id = l.decider_id
LEFT JOIN ticket_mappings m ON m.kind = @kind
LEFT JOIN ticket_integrations c ON c.id = m.integration_id
WHERE l.id IS NOT NULL OR m.create_ticket AND c.enabled AND EXISTS (SELECT 1 FROM ticket_requests r WHERE r.kind = @kind AND r.id = i.id AND r.open);

-- name: TicketRetryQueue :many
-- What has not reached the ticketing tools yet: tickets to be made, and later
-- steps that failed. Nothing is tried in a connection that is off.
SELECT l.*, c.name AS connection_name FROM ticket_links l JOIN ticket_integrations c ON c.id = l.connection_id AND c.enabled
WHERE l.done_at IS NULL AND (l.ticket_id = '' OR l.last_error <> '') ORDER BY l.created_at LIMIT @most;

-- name: TicketQueueLength :one
SELECT count(*) FROM ticket_links l JOIN ticket_integrations c ON c.id = l.connection_id AND c.enabled
WHERE l.done_at IS NULL AND (l.ticket_id = '' OR l.last_error <> '');

-- name: RetryTicketLink :execrows
UPDATE ticket_links SET next_at = now() WHERE id = @id AND done_at IS NULL;

-- name: ProblemDiagnostics :one
SELECT diagnostics FROM problem_reports WHERE id = @id;

-- name: TicketParties :many
SELECT display_name FROM users WHERE id = ANY(@ids::uuid[]);

-- name: TicketChanged :exec
-- Has the worker read a ticket at once. One that waits for another try, or
-- that is being worked on, is left alone.
WITH changed AS (
    UPDATE ticket_links SET next_at = now()
    WHERE connection_id = @connection_id AND done_at IS NULL AND ticket_id <> '' AND tries = 0 AND @ticket::text IN (ticket_id, number)
    RETURNING id
)
SELECT pg_notify('iglu_changes', 'worker:ticketing') FROM changed;
