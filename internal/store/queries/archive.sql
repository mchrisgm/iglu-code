-- Cold archive (spec §12.8).

-- name: ArchiveCandidates :many
-- Saved igloos that may be moved to the archive, longest saved first: not a
-- practice igloo or waiting to resume, and with no earlier archive still to be
-- removed.
SELECT * FROM igloos
WHERE status = 'saved' AND saved_at IS NOT NULL
  AND NOT practice AND wait_action IS NULL AND archive_ref = '' AND vmid IS NOT NULL
ORDER BY saved_at, id;

-- name: Archiving :one
-- How many igloos are being moved to the archive now: the only saving that
-- starts from saved, besides a copy and a transfer, whose details start with one of @others.
SELECT count(*) FROM igloos WHERE status = 'saving' AND saved_at IS NOT NULL
  AND NOT EXISTS (SELECT 1 FROM unnest(@others::text[]) o WHERE starts_with(status_detail, o));

-- name: RecordArchive :execrows
-- From here on the backup is the igloo, and its container may go: unless the
-- igloo was put on legal hold or cut off from the network meanwhile, which
-- keeps its save points.
UPDATE igloos SET archive_ref = @archive_ref, restore_from = @archive_ref, import_node = NULL, archived_at = now(),
    archive_vmid = vmid, archive_node = node, archive_ip = ip, archive_bytes = @archive_bytes
WHERE id = @id AND status = 'saving' AND NOT legal_hold AND network_cut_at IS NULL;

-- name: ForgetContainer :exec
-- An archived igloo's container is gone, and what only that container had.
UPDATE igloos SET vmid = NULL, ip = NULL, mac = NULL, save_points_bytes = 0, backups_bytes = 0,
    agent_token_hash = NULL, agent_control_sealed = NULL, agent_cert_fingerprint = ''
WHERE id = @id AND archived_at IS NOT NULL;

-- name: ForgetArchive :exec
-- An archive was removed from its storage, or is a backup again.
UPDATE igloos SET archive_ref = '', archive_vmid = NULL, archive_node = NULL, archive_ip = NULL, archive_bytes = 0, archive_is_backup = false
WHERE id = @id AND archive_ref = @archive_ref AND archived_at IS NULL;

-- name: Archives :many
-- Every igloo with a backup on the archive storage and nothing under way:
-- archived ones, and running ones whose archive is still to be removed.
SELECT * FROM igloos
WHERE archive_ref <> '' AND status IN ('archived', 'running', 'stopped', 'saved', 'error')
ORDER BY archived_at, id;

-- name: NoteArchiveNotice :execrows
-- Records a warning about to be sent; 0 rows means it was sent before. An
-- empty one forgets the last, so the next is sent afresh.
UPDATE igloos SET archive_notice = @notice, archive_notice_at = now() WHERE id = @id AND archive_notice <> @notice;

-- name: AgeIgloo :exec
-- Mock mode only (spec §30): the igloo as it would be @days from now. The date
-- in archive_notice moves too, as the warning is about the same move or
-- deletion.
UPDATE igloos SET status_at = status_at - make_interval(days => @days::int), saved_at = saved_at - make_interval(days => @days::int),
    archived_at = archived_at - make_interval(days => @days::int), archive_notice_at = archive_notice_at - make_interval(days => @days::int),
    archive_notice = CASE WHEN archive_notice = '' THEN '' ELSE split_part(archive_notice, ':', 1) || ':' ||
        to_char((substr(archive_notice, strpos(archive_notice, ':') + 1)::timestamptz - make_interval(days => @days::int)) AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"') END
WHERE id = @id;
