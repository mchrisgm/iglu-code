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
