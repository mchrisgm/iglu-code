-- name: CurrentSigningKey :one
SELECT * FROM config_signing_keys WHERE retired_at IS NULL;

-- name: InsertSigningKey :exec
-- A second server making its first key at the same moment loses quietly
-- and reads the winner's.
INSERT INTO config_signing_keys (id, public_key, private_key_sealed) VALUES (@id, @public_key, @private_key_sealed)
ON CONFLICT DO NOTHING;
