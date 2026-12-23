-- name: BusyIPs :many
-- Addresses in use or cooling down after a release.
SELECT ip FROM ip_allocations
WHERE released_at IS NULL OR released_at > now() - make_interval(secs => @cool_down_seconds::float8);

-- name: InsertIPAllocation :exec
INSERT INTO ip_allocations (ip, igloo_id) VALUES (@ip, @igloo_id);

-- name: SetIglooAddress :execrows
-- Records an igloo's address and MAC, once.
UPDATE igloos SET ip = @ip, mac = @mac WHERE id = @id AND ip IS NULL;

-- name: ReleaseIglooIP :execrows
UPDATE ip_allocations SET released_at = now() WHERE igloo_id = @igloo_id AND released_at IS NULL;

-- name: EgressIgloo :one
-- The igloo an egress request comes from, by its active address. A
-- quarantined, cut off or stopped igloo is not found, so it reaches nothing.
-- Its editors are shared while someone is invited into it (spec §12.19).
SELECT i.id, i.owner_id, i.settings_json, i.scm_providers,
  EXISTS (SELECT 1 FROM collab_sessions c WHERE c.igloo_id = i.id AND c.ends_at > now()) AS shared
FROM ip_allocations a JOIN igloos i ON i.id = a.igloo_id
WHERE a.ip = @ip AND a.released_at IS NULL AND i.status IN ('configuring', 'cloning', 'running') AND i.network_cut_at IS NULL;
