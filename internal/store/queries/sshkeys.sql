-- name: SSHKeysOf :many
SELECT * FROM ssh_keys WHERE user_id = @user_id ORDER BY created_at, id;

-- name: InsertSSHKey :one
INSERT INTO ssh_keys (user_id, label, public_key, fingerprint, created_at, expires_at)
VALUES (@user_id, @label, @public_key, @fingerprint, @created_at, @expires_at)
ON CONFLICT (fingerprint) DO NOTHING RETURNING *;

-- name: DeleteSSHKey :one
DELETE FROM ssh_keys WHERE id = @id AND user_id = @user_id RETURNING *;
