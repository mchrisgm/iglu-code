-- name: PackageRegistries :many
SELECT * FROM package_registries ORDER BY lower(name);

-- name: PackageRegistry :one
SELECT * FROM package_registries WHERE id = @id;

-- name: InsertPackageRegistry :one
INSERT INTO package_registries (id, name, ecosystem, url, auth_type, auth_secret_name, trusted_host, is_public_upstream, notes, enabled)
VALUES (@id, @name, @ecosystem, @url, @auth_type, @auth_secret_name, @trusted_host, @is_public_upstream, @notes, @enabled)
RETURNING id;

-- name: UpdatePackageRegistry :one
-- Changes a registry only at the version the caller read.
UPDATE package_registries SET name = @name, ecosystem = @ecosystem, url = @url, auth_type = @auth_type,
    auth_secret_name = @auth_secret_name, trusted_host = @trusted_host, is_public_upstream = @is_public_upstream,
    notes = @notes, enabled = @enabled, version = version + 1, updated_at = now()
WHERE id = @id AND version = @version
RETURNING id;

-- name: DeletePackageRegistry :execrows
DELETE FROM package_registries WHERE id = @id;
