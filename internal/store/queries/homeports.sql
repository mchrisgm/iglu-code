-- name: HomePort :one
-- The port of an igloo's app or of a site, if Iglu listens on it.
SELECT port FROM home_ports
WHERE port = ANY(@listening::integer[]) AND (igloo_id = @igloo_id AND app = @app OR site_id = @site_id);

-- name: LeaveHomePort :exec
DELETE FROM home_ports WHERE igloo_id = @igloo_id AND app = @app OR site_id = @site_id;

-- name: GiveHomePort :one
-- Gives a port that nobody has had, or else the free one that was given longest
-- ago. The caller holds the lock on giving ports.
INSERT INTO home_ports (port, igloo_id, app, site_id)
SELECT n.port, @igloo_id, @app, @site_id
FROM unnest(@listening::integer[]) AS n (port)
LEFT JOIN home_ports h ON h.port = n.port
LEFT JOIN sites s ON s.id = h.site_id
WHERE h.igloo_id IS NULL AND (h.site_id IS NULL OR s.ended_at IS NOT NULL)
ORDER BY h.given_at NULLS FIRST, n.port
LIMIT 1
ON CONFLICT (port) DO UPDATE SET igloo_id = EXCLUDED.igloo_id, app = EXCLUDED.app, site_id = EXCLUDED.site_id, given_at = now()
RETURNING port;

-- name: AtHomePort :one
-- What a port serves: an igloo's app, or a site by its name of now.
SELECT coalesce(i.short_id, '')::text AS igloo, h.app, coalesce(s.name, '')::text AS site
FROM home_ports h
LEFT JOIN igloos i ON i.id = h.igloo_id
LEFT JOIN sites s ON s.id = h.site_id AND s.ended_at IS NULL
WHERE h.port = @port;
