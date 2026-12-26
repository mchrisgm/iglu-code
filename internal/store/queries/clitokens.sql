-- name: InsertDeviceCode :exec
INSERT INTO device_codes (device_hash, user_code, scopes, machine, os, client_version, ip, created_at, expires_at)
VALUES (@device_hash, @user_code, @scopes, @machine, @os, @client_version, @ip, @created_at, @expires_at);

-- name: PendingDeviceCode :one
-- A device sign-in nobody has decided on yet.
SELECT scopes, machine, os, client_version, ip, created_at, expires_at FROM device_codes
WHERE user_code = @user_code AND approved IS NULL AND expires_at > @now;

-- name: DecideDeviceCode :one
UPDATE device_codes SET user_id = @user_id, approved = @approved::boolean
WHERE user_code = @user_code AND approved IS NULL AND expires_at > @now
RETURNING scopes, machine, os, client_version, ip, created_at, expires_at;

-- name: LockDeviceCode :one
SELECT d.*, coalesce(u.status, '')::text AS user_status, coalesce(u.display_name, '')::text AS display_name FROM device_codes d LEFT JOIN users u ON u.id = d.user_id
WHERE d.device_hash = @device_hash FOR UPDATE OF d;

-- name: PolledDeviceCode :exec
UPDATE device_codes SET last_polled_at = @now, poll_seconds = @poll_seconds WHERE device_hash = @device_hash;

-- name: DeleteDeviceCode :exec
DELETE FROM device_codes WHERE device_hash = @device_hash;

-- name: InsertCLIToken :one
INSERT INTO cli_tokens (user_id, scopes, token_hash, token_expires_at, refresh_hash, machine, os, client_version, ip, created_at, last_used_at, expires_at)
VALUES (@user_id, @scopes, @token_hash, @token_expires_at, @refresh_hash, @machine, @os, @client_version, @ip, @now, @now, @expires_at)
RETURNING id;

-- name: InsertAssistantToken :one
INSERT INTO cli_tokens (user_id, kind, scopes, token_hash, token_expires_at, refresh_hash, client_hash, machine, os, client_version, ip, auth_provider, authenticated_at, created_at, last_used_at, expires_at)
VALUES (@user_id, @kind, @scopes, @token_hash, @token_expires_at, @refresh_hash, @client_hash, @name, '', '', @ip, @auth_provider, @authenticated_at, @now, @now, @expires_at)
RETURNING id;

-- name: CLIToken :one
-- The person and scopes behind an access token that still holds: one of the
-- iglu command, or one of an assistant.
SELECT t.id, t.user_id, t.kind, t.scopes, t.auth_provider, t.authenticated_at, t.created_at, t.last_used_at, u.display_name, u.email
FROM cli_tokens t JOIN users u ON u.id = t.user_id
WHERE t.token_hash = @token_hash AND (t.kind <> 'command') = @assistant::boolean AND t.revoked_at IS NULL AND t.token_expires_at > @now AND u.status = 'active';

-- name: TouchCLIToken :exec
UPDATE cli_tokens SET last_used_at = @now WHERE id = @id;

-- name: LockCLIRefresh :one
-- The sign-in a refresh token belongs to, by its current token or the one
-- before. client_hash is the assistant's that shows it, and null for the iglu
-- command.
SELECT t.id, t.user_id, u.display_name, t.scopes, t.expires_at, (t.refresh_hash = @refresh_hash::bytea)::boolean AS current
FROM cli_tokens t JOIN users u ON u.id = t.user_id
WHERE (t.refresh_hash = @refresh_hash::bytea OR t.spent_refresh_hash = @refresh_hash::bytea)
  AND t.client_hash IS NOT DISTINCT FROM sqlc.narg(client_hash)::bytea
  AND t.revoked_at IS NULL AND t.expires_at > @now AND u.status = 'active'
FOR UPDATE OF t;

-- name: RotateCLIToken :exec
UPDATE cli_tokens SET token_hash = @token_hash, token_expires_at = @token_expires_at, spent_refresh_hash = refresh_hash,
    refresh_hash = @refresh_hash, last_used_at = @now
WHERE id = @id;

-- name: CLITokensOf :many
SELECT id, kind, scopes, machine, os, client_version, ip, auth_provider, authenticated_at, created_at, last_used_at, expires_at FROM cli_tokens
WHERE user_id = @user_id AND revoked_at IS NULL AND expires_at > @now
ORDER BY last_used_at DESC, id;

-- name: RevokeCLIToken :execrows
UPDATE cli_tokens SET revoked_at = @now WHERE id = @id AND user_id = @user_id AND revoked_at IS NULL AND expires_at > @now;

-- name: ConfirmAssistant :execrows
-- The person has shown again that it is them, for the admin rights of their
-- assistant.
UPDATE cli_tokens SET auth_provider = @auth_provider, authenticated_at = @authenticated_at
WHERE id = @id AND user_id = @user_id AND kind <> 'command' AND revoked_at IS NULL AND expires_at > @now;

-- name: RevokeCLITokenBySecret :one
-- Signing out from the machine itself, with either of its tokens.
UPDATE cli_tokens t SET revoked_at = @now FROM users u
WHERE u.id = t.user_id AND (t.token_hash = @secret_hash::bytea OR t.refresh_hash = @secret_hash::bytea) AND t.revoked_at IS NULL
RETURNING t.id, t.user_id, u.display_name;

-- name: RevokeCLITokensOf :execrows
UPDATE cli_tokens SET revoked_at = @now WHERE user_id = @user_id AND revoked_at IS NULL;

-- name: SweepCLITokens :exec
DELETE FROM cli_tokens WHERE expires_at <= @now::timestamptz OR revoked_at <= @now::timestamptz;

-- name: SweepDeviceCodes :exec
DELETE FROM device_codes WHERE expires_at <= @now;

-- name: InsertAssistantCode :exec
INSERT INTO assistant_codes (code_hash, user_id, scopes, client_hash, name, redirect_uri, challenge, auth_provider, authenticated_at, expires_at)
VALUES (@code_hash, @user_id, @scopes, @client_hash, @name, @redirect_uri, @challenge, @auth_provider, @authenticated_at, @expires_at);

-- name: TakeAssistantCode :one
-- A code works once, whatever comes of it.
WITH taken AS (DELETE FROM assistant_codes WHERE code_hash = @code_hash RETURNING *)
SELECT taken.*, u.status AS user_status, u.display_name FROM taken JOIN users u ON u.id = taken.user_id;

-- name: SweepAssistantCodes :exec
DELETE FROM assistant_codes WHERE expires_at <= @now;
