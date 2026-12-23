-- name: InsertTunnel :one
INSERT INTO tunnels (kind, user_id, igloo_id, token_id, ssh_key_id, site_id, port, joined_id, opened_at, seen_at)
VALUES (@kind, @user_id, @igloo_id, @token_id, @ssh_key_id, @site_id, @port, @joined_id, @now, @now) RETURNING id;

-- name: ShareDesktop :exec
-- An open desktop can be joined from now on.
UPDATE tunnels SET gateway_id = @gateway_id WHERE id = @id AND closed_at IS NULL;

-- name: OwnersDesktop :one
-- The desktop of an igloo that its owner has open, which guests join (spec §12.19).
SELECT t.id, t.gateway_id FROM tunnels t JOIN igloos i ON i.id = t.igloo_id AND i.owner_id = t.user_id
WHERE t.igloo_id = @igloo_id AND t.kind = 'desktop' AND t.closed_at IS NULL AND t.gateway_id <> '' ORDER BY t.opened_at DESC LIMIT 1;

-- name: SaveTunnels :exec
-- The bytes so far of the tunnels a server holds, and that it still does.
UPDATE tunnels t SET bytes_in = x.bytes_in, bytes_out = x.bytes_out, seen_at = @now
FROM (SELECT unnest(@ids::uuid[]) AS id, unnest(@bytes_in::bigint[]) AS bytes_in, unnest(@bytes_out::bigint[]) AS bytes_out) x
WHERE t.id = x.id AND t.closed_at IS NULL;

-- name: CloseTunnel :execrows
UPDATE tunnels SET closed_at = @now, seen_at = @now, close_reason = @reason, bytes_in = @bytes_in, bytes_out = @bytes_out
WHERE id = @id AND closed_at IS NULL;

-- name: CloseLostTunnels :many
-- Ends the tunnels of a server that stopped without closing them.
UPDATE tunnels SET closed_at = seen_at, close_reason = 'server_stopped'
WHERE closed_at IS NULL AND seen_at < @before RETURNING *;

-- name: LiveCLISignIns :many
-- Which of these sign-ins of the iglu command still hold.
SELECT t.id FROM cli_tokens t JOIN users u ON u.id = t.user_id
WHERE t.id = ANY(@ids::uuid[]) AND t.revoked_at IS NULL AND t.token_expires_at > @now AND u.status = 'active';

-- name: TunnelsToCut :many
-- Which of these open tunnels must close, and why (spec §15.1, §15.2, §24.7).
-- An igloo that stops ends its connections itself, and one being saved or
-- patched keeps them. An SSH connection has no sign-in to end it, so its key,
-- its person and the igloo's own switch are looked at here (spec §26.3). Who may
-- use a desktop is asked elsewhere, as support staff may too (§12.18, §20); the
-- gateway in front of it can take minutes to see that its Windows is gone.
SELECT x.id, x.why::text AS why FROM (
    SELECT t.id, CASE
        WHEN t.killed_at IS NOT NULL THEN 'killed'
        WHEN i.id IS NULL OR i.owner_id <> t.user_id AND t.kind <> 'desktop' THEN 'not_owner'
        WHEN i.status = 'quarantined' OR i.quarantine_json <> '{}'::jsonb THEN 'quarantined'
        WHEN i.network_cut_at IS NOT NULL OR EXISTS (SELECT 1 FROM ops_stop_items o JOIN ops_freezes f ON f.stop_id = o.stop_id
            WHERE o.igloo_id = i.id AND f.lifted_at IS NULL) THEN 'emergency_stop'
        WHEN t.kind = 'desktop' AND i.status = 'starting' THEN 'not_ready'
        WHEN t.kind = 'desktop' AND i.status IN ('queued', 'creating', 'stopped', 'saved', 'archived', 'error', 'deleting') THEN 'not_running'
        WHEN t.joined_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM tunnels o WHERE o.id = t.joined_id AND o.closed_at IS NULL) THEN 'owner_left'
        WHEN s.ended_at IS NOT NULL OR s.state IN ('paused', 'suspended') THEN 'site_closed'
        WHEN t.kind = 'ssh' AND (k.id IS NULL OR k.expires_at <= @now::timestamptz OR u.status <> 'active') THEN 'signed_out'
        WHEN t.kind = 'ssh' AND i.settings_json->>'sync.local_ide' IS DISTINCT FROM 'ssh_gateway' THEN 'not_allowed'
        ELSE '' END AS why
    FROM tunnels t LEFT JOIN igloos i ON i.id = t.igloo_id LEFT JOIN sites s ON s.id = t.site_id
        LEFT JOIN ssh_keys k ON k.id = t.ssh_key_id JOIN users u ON u.id = t.user_id
    WHERE t.id = ANY(@ids::uuid[])) x
WHERE x.why <> '';

-- name: MarkIgloosUsed :exec
-- Bytes through a tunnel are someone at work (spec §24.7). At most one write
-- a minute for each igloo. As MarkIglooUsed, it keeps the hour for a rule.
WITH u AS (UPDATE igloos i SET last_active_at = @now::timestamptz WHERE i.id = ANY(@ids::uuid[]) AND i.last_active_at < @before::timestamptz RETURNING i.owner_id)
INSERT INTO active_hours (user_id, hour) SELECT DISTINCT u.owner_id, date_trunc('hour', @now::timestamptz) FROM u
WHERE EXISTS (SELECT 1 FROM anomaly_rules WHERE signal = 'out_of_hours' AND enabled) ON CONFLICT DO NOTHING;

-- name: OpenTunnel :one
SELECT * FROM tunnels WHERE id = @id AND closed_at IS NULL;

-- name: KillTunnel :execrows
UPDATE tunnels SET killed_at = @now WHERE id = @id AND closed_at IS NULL AND killed_at IS NULL;

-- name: PurgeTunnels :execrows
DELETE FROM tunnels WHERE id IN (
    SELECT t.id FROM tunnels t
    WHERE t.closed_at < @before
      AND NOT EXISTS (SELECT 1 FROM igloos h WHERE h.legal_hold AND (h.id = t.igloo_id OR h.owner_id = t.user_id))
    LIMIT @max_rows);
