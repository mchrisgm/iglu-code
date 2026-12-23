-- name: StorageChecks :many
-- Newest first, so the first row with a folder's marker is its last check.
SELECT * FROM storage_checks ORDER BY checked_at DESC, node, kind DESC, name;

-- name: SaveStorageCheck :exec
-- An older report than the one stored changes nothing.
INSERT INTO storage_checks (node, kind, name, type, marker, encrypted, cipher, keys_loaded, detail, source, checked_at)
VALUES (@node, @kind, @name, @type, @marker, @encrypted, @cipher, @keys_loaded, @detail, @source, @checked_at)
ON CONFLICT (node, kind, name) DO UPDATE SET type = excluded.type, marker = excluded.marker, encrypted = excluded.encrypted,
    cipher = excluded.cipher, keys_loaded = excluded.keys_loaded, detail = excluded.detail, source = excluded.source,
    checked_at = excluded.checked_at
WHERE excluded.checked_at >= storage_checks.checked_at;

-- name: DropStorageChecksBefore :exec
DELETE FROM storage_checks WHERE checked_at < @before;

-- name: EncryptedNodes :many
-- The nodes whose storage of this name was found encrypted since then.
SELECT node FROM storage_checks WHERE kind = 'storage' AND name = @storage AND encrypted AND checked_at > @since;
