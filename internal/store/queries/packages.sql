-- name: PackageRegistries :many
SELECT * FROM package_registries ORDER BY lower(name);

-- name: PackageRegistry :one
SELECT * FROM package_registries WHERE id = @id;

-- name: InsertPackageRegistry :one
INSERT INTO package_registries (id, name, ecosystem, url, auth_type, auth_secret_name, ca_bundle_name, trusted_host, is_public_upstream, notes, enabled)
VALUES (@id, @name, @ecosystem, @url, @auth_type, @auth_secret_name, sqlc.narg(ca_bundle_name), @trusted_host, @is_public_upstream, @notes, @enabled)
RETURNING id;

-- name: UpdatePackageRegistry :one
-- Changes a registry only at the version the caller read.
UPDATE package_registries SET name = @name, ecosystem = @ecosystem, url = @url, auth_type = @auth_type,
    auth_secret_name = @auth_secret_name, ca_bundle_name = sqlc.narg(ca_bundle_name), trusted_host = @trusted_host, is_public_upstream = @is_public_upstream,
    notes = @notes, enabled = @enabled, version = version + 1, updated_at = now()
WHERE id = @id AND version = @version
RETURNING id;

-- name: DeletePackageRegistry :execrows
-- Deletes a registry only while no profile uses it, as an entry or an npm scope.
DELETE FROM package_registries r WHERE r.id = @id
  AND NOT EXISTS (SELECT 1 FROM package_profiles p, jsonb_each(p.entries_json) e WHERE e.value @> to_jsonb(r.id))
  AND NOT EXISTS (SELECT 1 FROM package_profiles p, jsonb_each_text(coalesce(p.extra_config_json->'npm'->'scopes', '{}')) sc
                  WHERE sc.value = r.id);

-- name: PackageProfiles :many
SELECT * FROM package_profiles ORDER BY lower(name);

-- name: PackageProfile :one
SELECT * FROM package_profiles WHERE id = @id;

-- name: InsertPackageProfile :one
INSERT INTO package_profiles (id, name, description, entries_json, extra_config_json)
VALUES (@id, @name, @description, @entries_json, @extra_config_json)
RETURNING id;

-- name: UpdatePackageProfile :one
-- Changes a profile only at the version the caller read.
UPDATE package_profiles SET name = @name, description = @description, entries_json = @entries_json,
    extra_config_json = @extra_config_json, version = version + 1, updated_at = now()
WHERE id = @id AND version = @version
RETURNING id;

-- name: DeletePackageProfile :execrows
-- Deletes a profile only while no policy and no igloo names it.
DELETE FROM package_profiles p WHERE p.id = @id
  AND NOT EXISTS (SELECT 1 FROM policies po WHERE po.fields->'packages.package_profiles' @> to_jsonb(p.id))
  AND NOT EXISTS (SELECT 1 FROM igloos i WHERE i.settings_json->'packages.package_profiles' @> to_jsonb(p.id));

-- name: ProfileAddresses :many
-- The addresses igloos using the named profiles reach (§9.4): enabled
-- registries used as entries or npm scopes, and conda's custom channels.
SELECT r.url::text AS address FROM package_registries r
WHERE r.enabled AND EXISTS (SELECT 1 FROM package_profiles p WHERE p.id = ANY(@ids::text[]) AND (
    EXISTS (SELECT 1 FROM jsonb_each(p.entries_json) e WHERE e.value @> to_jsonb(r.id))
    OR EXISTS (SELECT 1 FROM jsonb_each_text(coalesce(p.extra_config_json->'npm'->'scopes', '{}')) sc WHERE sc.value = r.id)))
UNION
SELECT c.value::text FROM package_profiles p, jsonb_each_text(coalesce(p.extra_config_json->'conda'->'custom_channels', '{}')) c
WHERE p.id = ANY(@ids::text[]);

-- name: CABundles :many
SELECT * FROM ca_bundles ORDER BY lower(name);

-- name: CABundle :one
SELECT * FROM ca_bundles WHERE id = @id;

-- name: InsertCABundle :one
INSERT INTO ca_bundles (id, name, pem, notes) VALUES (@id, @name, @pem, @notes) RETURNING id;

-- name: UpdateCABundle :one
-- Changes a bundle only at the version the caller read.
UPDATE ca_bundles SET name = @name, pem = @pem, notes = @notes, version = version + 1, updated_at = now()
WHERE id = @id AND version = @version
RETURNING id;

-- name: DeleteCABundle :execrows
-- A registry that points at the bundle stops this with a foreign key error.
DELETE FROM ca_bundles WHERE id = @id;
