-- name: StatusOverrides :many
-- Overrides in force for the status page (spec §19.6).
SELECT component, state, message, expires_at FROM status_overrides
WHERE expires_at IS NULL OR expires_at > now()
ORDER BY component;

-- name: SetStatusOverride :exec
INSERT INTO status_overrides (component, state, message, expires_at, set_by)
VALUES (@component, @state, @message, sqlc.narg(expires_at), @set_by)
ON CONFLICT (component) DO UPDATE SET state = EXCLUDED.state, message = EXCLUDED.message,
    expires_at = EXCLUDED.expires_at, set_by = EXCLUDED.set_by, set_at = now();

-- name: ClearStatusOverride :execrows
DELETE FROM status_overrides WHERE component = @component;
