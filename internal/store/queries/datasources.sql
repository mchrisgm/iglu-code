-- name: DataSources :many
SELECT * FROM data_sources ORDER BY lower(name);

-- name: DataSource :one
SELECT * FROM data_sources WHERE slug = @slug;

-- name: InsertDataSource :one
INSERT INTO data_sources (slug, name, description, type, owner_user_ids, steward_group_id, environment, classification,
    config_json, auth_modes_allowed, secret_refs_json, discoverable, barrier_side, tags, docs_url, review_due_at,
    owner_can_grant_directly, enabled)
VALUES (@slug, @name, @description, @type, @owner_user_ids, sqlc.narg(steward_group_id), @environment, @classification,
    @config_json, @auth_modes_allowed, @secret_refs_json, @discoverable, @barrier_side, @tags, @docs_url, sqlc.narg(review_due_at),
    @owner_can_grant_directly, @enabled)
RETURNING slug;

-- name: UpdateDataSource :one
-- Changes a source only at the version the caller read. The slug and type
-- stay: igloos, rules and paths name the slug, and the config belongs to the type.
UPDATE data_sources SET name = @name, description = @description, owner_user_ids = @owner_user_ids,
    steward_group_id = sqlc.narg(steward_group_id), environment = @environment, classification = @classification,
    config_json = @config_json, auth_modes_allowed = @auth_modes_allowed, secret_refs_json = @secret_refs_json,
    discoverable = @discoverable, barrier_side = @barrier_side, tags = @tags, docs_url = @docs_url,
    review_due_at = sqlc.narg(review_due_at), owner_can_grant_directly = @owner_can_grant_directly, enabled = @enabled,
    version = version + 1, updated_at = now()
WHERE slug = @slug AND version = @version
RETURNING slug;

-- name: DeleteDataSource :execrows
DELETE FROM data_sources WHERE slug = @slug;

-- name: ActiveUsersAmong :many
SELECT id FROM users WHERE id = ANY(@ids::uuid[]) AND status = 'active';
