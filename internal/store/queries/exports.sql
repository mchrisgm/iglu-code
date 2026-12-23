-- Full exports of igloos (spec §25.3).

-- name: InsertIglooExport :one
INSERT INTO igloo_exports (igloo_id, igloo_name, owner_id, exported_by, reason, made_of, storage, node, created_at)
VALUES (@igloo_id, @igloo_name, @owner_id, @exported_by, @reason, @made_of, @storage, @node, @now)
RETURNING *;

-- name: EndIglooExport :exec
UPDATE igloo_exports SET status = @status, file = @file, bytes = @bytes, problem = @problem, ended_at = @now
WHERE id = @id AND status = 'making';

-- name: EndLostIglooExports :many
-- Exports that no server is making any more: their igloo has moved on. One
-- that is saving for another reason by now is looked at again later.
UPDATE igloo_exports e SET status = 'failed', problem = 'Iglu stopped while it was made.', ended_at = @now
WHERE status = 'making' AND NOT EXISTS (SELECT 1 FROM igloos i WHERE i.id = e.igloo_id AND i.status = 'saving')
RETURNING *;

-- name: IglooExports :many
-- Every export Iglu knows of, newest first.
SELECT sqlc.embed(e), o.display_name AS owner_name, coalesce(b.display_name, '')::text AS by_name
FROM igloo_exports e JOIN users o ON o.id = e.owner_id LEFT JOIN users b ON b.id = e.exported_by
ORDER BY e.created_at DESC, e.id;

-- name: DeleteIglooExport :execrows
DELETE FROM igloo_exports WHERE id = @id AND status <> 'making';
