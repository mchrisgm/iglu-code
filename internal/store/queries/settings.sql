-- name: GetSetting :one
SELECT key, value_json, updated_by, updated_at, change_request_id
FROM settings
WHERE key = $1;
