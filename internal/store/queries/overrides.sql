-- name: ListOverrides :many
SELECT o.user_id, u.display_name AS user_name, o.fields, o.reason, o.expires_at, o.version,
       coalesce(b.display_name, '')::text AS updated_by, o.updated_at
FROM user_overrides o
JOIN users u ON u.id = o.user_id
LEFT JOIN users b ON b.id = o.updated_by
ORDER BY lower(u.display_name), o.user_id;

-- name: InsertOverride :execrows
INSERT INTO user_overrides (user_id, fields, reason, expires_at, updated_by)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (user_id) DO NOTHING;

-- name: UpdateOverride :execrows
-- Changes an override if it is still at the version the caller read.
UPDATE user_overrides SET fields = $2, reason = $3, expires_at = $4, updated_by = $5,
    version = version + 1, updated_at = now()
WHERE user_id = $1 AND version = @read_version;

-- name: DeleteOverride :execrows
DELETE FROM user_overrides WHERE user_id = $1;

-- name: ActiveOverrideOf :one
-- A person's override while it is in force (spec §5.3 step 3).
SELECT fields, reason, expires_at FROM user_overrides
WHERE user_id = $1 AND (expires_at IS NULL OR expires_at > now());
