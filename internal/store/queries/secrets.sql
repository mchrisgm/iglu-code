-- name: CatalogSecrets :many
SELECT s.*, coalesce(u.display_name, '') AS owner_name
FROM secrets_catalog s LEFT JOIN users u ON u.id = s.owner_user_id
ORDER BY lower(s.name);

-- name: CatalogSecret :one
SELECT s.*, coalesce(u.display_name, '') AS owner_name
FROM secrets_catalog s LEFT JOIN users u ON u.id = s.owner_user_id
WHERE s.id = @id;

-- name: InsertCatalogSecret :one
INSERT INTO secrets_catalog (id, name, description, keyvault_secret_name, env_var_name, owner_user_id, classification)
VALUES (@id, @name, @description, @keyvault_secret_name, @env_var_name, sqlc.narg(owner_user_id), @classification)
RETURNING id;

-- name: UpdateCatalogSecret :one
-- Changes a secret's entry only at the version the caller read.
UPDATE secrets_catalog SET name = @name, description = @description, keyvault_secret_name = @keyvault_secret_name,
    env_var_name = @env_var_name, owner_user_id = sqlc.narg(owner_user_id), classification = @classification,
    version = version + 1, updated_at = now()
WHERE id = @id AND version = @version
RETURNING id;

-- name: DeleteCatalogSecret :execrows
DELETE FROM secrets_catalog WHERE id = @id;

-- name: DeliveredSecrets :one
-- The catalogue ids last handed to an igloo (spec §12.10).
SELECT delivered_secrets FROM igloos WHERE id = @id;

-- name: SetDeliveredSecrets :exec
UPDATE igloos SET delivered_secrets = @ids::text[] WHERE id = @id;
