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

-- name: InsertDownloadRequest :one
INSERT INTO download_requests (id, igloo_id, igloo_name, requester_id, justification, files, total_bytes, checks, rules,
    group_ids, approvals_needed, expires_at)
VALUES (@id, @igloo_id, @igloo_name, @requester_id, @justification, @files, @total_bytes, @checks, @rules,
    @group_ids, @approvals_needed, @expires_at)
RETURNING *;

-- name: DownloadRequest :one
SELECT sqlc.embed(r), u.display_name AS requester_name
FROM download_requests r JOIN users u ON u.id = r.requester_id WHERE r.id = @id;

-- name: DownloadRequestsOf :many
-- A person's own requests, newest first.
SELECT sqlc.embed(r), u.display_name AS requester_name
FROM download_requests r JOIN users u ON u.id = r.requester_id
WHERE r.requester_id = @requester_id ORDER BY r.created_at DESC LIMIT 200;
