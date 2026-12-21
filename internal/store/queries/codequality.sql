-- name: CodeQualityProfiles :many
SELECT * FROM code_quality_profiles ORDER BY lower(name);

-- name: CodeQualityProfile :one
SELECT * FROM code_quality_profiles WHERE id = @id;

-- name: InsertCodeQualityProfile :one
INSERT INTO code_quality_profiles (id, name, description, hooks, max_file_kb, ruff_toml, prettierrc)
VALUES (@id, @name, @description, @hooks, @max_file_kb, @ruff_toml, @prettierrc)
RETURNING id;

-- name: UpdateCodeQualityProfile :one
-- Changes a profile only at the version the caller read.
UPDATE code_quality_profiles SET name = @name, description = @description, hooks = @hooks,
    max_file_kb = @max_file_kb, ruff_toml = @ruff_toml, prettierrc = @prettierrc,
    version = version + 1, updated_at = now()
WHERE id = @id AND version = @version
RETURNING id;
