-- name: CurrentSigningKey :one
SELECT * FROM config_signing_keys WHERE retired_at IS NULL;

-- name: InsertSigningKey :exec
-- A second server making its first key at the same moment loses quietly
-- and reads the winner's.
INSERT INTO config_signing_keys (id, public_key, private_key_sealed) VALUES (@id, @public_key, @private_key_sealed)
ON CONFLICT DO NOTHING;

-- name: UserPrincipalNames :many
-- How a bundle names people: the Microsoft sign-in name, else the address.
SELECT u.id, coalesce((SELECT i.login FROM identities i WHERE i.user_id = u.id AND i.provider = 'microsoft' ORDER BY i.linked_at LIMIT 1),
                      nullif(u.email, ''), '')::text AS upn
FROM users u;

-- name: TemplateMetadata :many
-- What a bundle carries of each template version: never its disk, keys or scans.
SELECT id, version, name, description, flavour, status, min_role, built_at FROM templates ORDER BY id, version;
