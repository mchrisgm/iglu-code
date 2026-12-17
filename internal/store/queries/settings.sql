-- name: GetSetting :one
SELECT key, value_json, updated_by, updated_at, change_request_id
FROM settings
WHERE key = $1;

-- name: ListSettings :many
SELECT key, value_json
FROM settings
ORDER BY key;

-- name: UpsertSetting :exec
INSERT INTO settings (key, value_json)
VALUES ($1, $2)
ON CONFLICT (key) DO UPDATE
SET value_json = EXCLUDED.value_json, updated_at = now();

-- name: SeedSetting :exec
-- Stores a first-start value; a value that is already stored wins.
INSERT INTO settings (key, value_json)
VALUES ($1, $2)
ON CONFLICT (key) DO NOTHING;

-- name: ListSettingValues :many
-- For the Settings screens: each stored value with who last changed it.
SELECT s.key, s.value_json, s.updated_at, COALESCE(u.display_name, '')::text AS updated_by
FROM settings s
LEFT JOIN users u ON u.id = s.updated_by
ORDER BY s.key;
