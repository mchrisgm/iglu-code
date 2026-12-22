-- name: SSHKeysOf :many
SELECT * FROM ssh_keys WHERE user_id = @user_id ORDER BY created_at, id;

-- name: InsertSSHKey :one
INSERT INTO ssh_keys (user_id, label, public_key, fingerprint, created_at, expires_at)
VALUES (@user_id, @label, @public_key, @fingerprint, @created_at, @expires_at)
ON CONFLICT (fingerprint) DO NOTHING RETURNING *;

-- name: DeleteSSHKey :one
DELETE FROM ssh_keys WHERE id = @id AND user_id = @user_id RETURNING *;

-- name: SSHKeyByFingerprint :one
SELECT sqlc.embed(k), u.status AS user_status, u.display_name FROM ssh_keys k JOIN users u ON u.id = k.user_id
WHERE k.fingerprint = @fingerprint;

-- name: SSHKeyUsed :exec
UPDATE ssh_keys SET last_used_at = @now WHERE id = @id;

-- name: IglooByName :one
-- The person's igloo that an SSH connection names (spec §26.3).
SELECT * FROM igloos WHERE owner_id = @owner_id AND name = @name;
