-- name: CustomTutorials :many
SELECT * FROM custom_tutorials ORDER BY id;

-- name: CustomTutorial :one
SELECT * FROM custom_tutorials WHERE id = $1;

-- name: InsertCustomTutorial :one
INSERT INTO custom_tutorials (id, document) VALUES ($1, $2)
ON CONFLICT (id) DO NOTHING
RETURNING *;

-- name: UpdateCustomTutorial :one
-- Saves a tutorial only if nobody saved it since the editor read it.
UPDATE custom_tutorials SET document = @document, revision = revision + 1, updated_at = now()
WHERE id = @id AND revision = @revision
RETURNING *;

-- name: DeleteCustomTutorial :execrows
DELETE FROM custom_tutorials WHERE id = $1;

-- name: PoliciesNamingTutorial :many
-- The policies whose required training or data access rules name a
-- tutorial, which deleting it would quietly undo.
SELECT name FROM policies
WHERE jsonb_path_exists(fields, '$."learning.required_tutorials"[*] ? (@.id == $id)', jsonb_build_object('id', @id::text))
   OR jsonb_path_exists(fields, '$."data.data_access"[*].conditions.require_tutorials[*] ? (@ == $id)', jsonb_build_object('id', @id::text))
ORDER BY name;
