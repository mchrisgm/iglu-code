-- name: SaveVMCredentials :exec
-- A Windows igloo's new password, and the certificate its desktop shows (spec §12.18).
INSERT INTO vm_credentials (igloo_id, secret_enc, cert_sha256, rotated_at) VALUES (@igloo_id, @secret_enc, @cert_sha256, now())
ON CONFLICT (igloo_id) DO UPDATE SET secret_enc = excluded.secret_enc, cert_sha256 = excluded.cert_sha256, rotated_at = excluded.rotated_at;

-- name: VMCredentials :one
SELECT * FROM vm_credentials WHERE igloo_id = @igloo_id;

-- name: CountWindowsIgloos :one
-- How many Windows igloos there are, for the licences; practice igloos are made up.
SELECT count(*) FROM igloos WHERE workspace_kind = 'vm_windows' AND NOT practice;

-- name: InsertDesktopSession :exec
INSERT INTO desktop_sessions (id, igloo_id, igloo_name, owner_id, user_id, started_at, file)
VALUES (@id, @igloo_id, @igloo_name, @owner_id, @user_id, @started_at, @file);

-- name: EndDesktopSession :exec
UPDATE desktop_sessions SET ended_at = @ended_at, bytes = @bytes WHERE id = @id;

-- name: EndLostDesktopSessions :many
-- Recordings whose server stopped before it wrote that they ended.
UPDATE desktop_sessions d SET ended_at = t.closed_at FROM tunnels t
WHERE t.id = d.id AND d.ended_at IS NULL AND t.closed_at IS NOT NULL RETURNING d.*;

-- name: SizeDesktopSession :exec
UPDATE desktop_sessions SET bytes = @bytes WHERE id = @id;

-- name: DeleteDesktopSession :exec
-- One that never showed a picture. The trigger has its file deleted.
DELETE FROM desktop_sessions WHERE id = @id;

-- name: OpenDesktops :many
-- Which of these connections are open.
SELECT id FROM tunnels WHERE id = ANY(@ids::uuid[]) AND closed_at IS NULL;

-- name: DesktopSessions :many
-- The recorded desktops, for a command auditor: one person's, one igloo's or
-- both, newest first, before another recording.
SELECT d.*, o.display_name AS owner_name, u.display_name AS user_name
FROM desktop_sessions d JOIN users o ON o.id = d.owner_id JOIN users u ON u.id = d.user_id
WHERE (sqlc.narg(user_id)::uuid IS NULL OR d.owner_id = sqlc.narg(user_id) OR d.user_id = sqlc.narg(user_id))
  AND (sqlc.narg(igloo_id)::uuid IS NULL OR d.igloo_id = sqlc.narg(igloo_id))
  AND d.started_at >= @from_at AND d.started_at < @to_at
  AND (sqlc.narg(before)::uuid IS NULL OR (d.started_at, d.id) < (SELECT b.started_at, b.id FROM desktop_sessions b WHERE b.id = sqlc.narg(before)))
ORDER BY d.started_at DESC, d.id DESC
LIMIT @max_rows;

-- name: DesktopSession :one
SELECT * FROM desktop_sessions WHERE id = @id;

-- name: PurgeDesktopSessions :execrows
DELETE FROM desktop_sessions WHERE id IN (
    SELECT d.id FROM desktop_sessions d
    WHERE d.ended_at < @before
      AND NOT EXISTS (SELECT 1 FROM igloos h WHERE h.legal_hold AND (h.id = d.igloo_id OR h.owner_id IN (d.owner_id, d.user_id)))
    LIMIT @max_rows);

-- name: DesktopFilesGone :many
SELECT file FROM desktop_files_gone ORDER BY since LIMIT 500;

-- name: ForgetDesktopFile :exec
DELETE FROM desktop_files_gone WHERE file = @file;
