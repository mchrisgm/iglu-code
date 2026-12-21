-- name: DLPPatterns :many
SELECT * FROM dlp_patterns ORDER BY lower(name);

-- name: DLPPattern :one
SELECT * FROM dlp_patterns WHERE id = @id;

-- name: InsertDLPPattern :one
INSERT INTO dlp_patterns (id, name, description, regex)
VALUES (@id, @name, @description, @regex)
RETURNING id;

-- name: UpdateDLPPattern :one
-- Changes a pattern only at the version the caller read.
UPDATE dlp_patterns SET name = @name, description = @description, regex = @regex,
    version = version + 1, updated_at = now()
WHERE id = @id AND version = @version
RETURNING id;
