-- name: GetSetting :one
SELECT key, value_json, updated_by, updated_at, change_request_id
FROM settings
WHERE key = $1;

-- name: ListSettings :many
SELECT key, value_json
FROM settings
ORDER BY key;

-- name: UpsertSetting :exec
-- updated_by is null for a change no person made. The change request that
-- made it, if any, is stamped afterwards in the same transaction.
INSERT INTO settings (key, value_json, updated_by)
VALUES ($1, $2, $3)
ON CONFLICT (key) DO UPDATE
SET value_json = EXCLUDED.value_json, updated_by = EXCLUDED.updated_by, updated_at = now(), change_request_id = NULL;

-- name: DeleteSetting :exec
-- Back to the built-in default.
DELETE FROM settings WHERE key = $1;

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

-- name: UpsertCeiling :exec
INSERT INTO setting_ceilings (key, value_json, updated_by)
VALUES ($1, $2, $3)
ON CONFLICT (key) DO UPDATE
SET value_json = EXCLUDED.value_json, updated_by = EXCLUDED.updated_by, updated_at = now(), change_request_id = NULL;

-- name: DeleteCeiling :exec
DELETE FROM setting_ceilings WHERE key = $1;

-- name: ListCeilings :many
SELECT key, value_json
FROM setting_ceilings
ORDER BY key;

-- name: CompanyProvider :one
-- The company sign-in (spec §35.1), for a rule that SQL does not decide.
SELECT company_provider()::text;
