-- Recovery at another site (spec §15.3, disaster recovery), for iglu-admin dr.

-- name: SiteIgloos :many
-- Every igloo that has a container or an archive, the last used first.
SELECT i.id, i.name, i.owner_id, u.display_name AS owner_name, i.status, i.error, i.vmid, i.last_active_at,
       greatest(i.created_at, i.resumed_at)::timestamptz AS made_at, i.archive_ref, i.archived_at, i.wait_action
FROM igloos i JOIN users u ON u.id = i.owner_id
WHERE (i.vmid IS NOT NULL OR i.archived_at IS NOT NULL) AND i.status <> 'deleting'
ORDER BY i.last_active_at DESC, i.id;

-- name: StandInBackup :execrows
-- The igloo is its backup from here on, unless it changed meanwhile. @node has
-- the backup storage; placement picks where the igloo runs.
UPDATE igloos SET status = 'archived', status_at = now(), status_detail = '', error = '',
    archive_ref = @volid, restore_from = @volid, archived_at = now(), archive_is_backup = true,
    node = @node::text, archive_vmid = vmid, archive_node = @node::text, archive_ip = ip, archive_bytes = @bytes, archive_notice = '',
    wait_action = NULL, wait_save_point = NULL, wait_group_id = NULL, wait_reason = '', wait_since = NULL, wait_until = NULL, wait_priority = 0
WHERE id = @id AND status = @was AND vmid IS NOT NULL;

-- name: QueueReturn :exec
-- Puts an igloo in the admission queue at its place in the order igloos come
-- back in.
UPDATE igloos SET wait_action = 'start', wait_reason = @reason, wait_priority = @priority,
    wait_since = now() + make_interval(secs => sqlc.arg(place)::float8 / 1000), wait_until = now() + make_interval(days => @days::int)
WHERE id = @id;

-- name: MoveArchives :execrows
-- The archives are on @storage, which has another name than where they were
-- made: a backup keeps the rest of its volume id when it is synced.
UPDATE igloos SET archive_ref = @storage::text || substr(archive_ref, strpos(archive_ref, ':')),
    restore_from = CASE WHEN restore_from = archive_ref THEN @storage::text || substr(archive_ref, strpos(archive_ref, ':')) ELSE restore_from END
WHERE archive_ref <> '' AND NOT archive_is_backup AND split_part(archive_ref, ':', 1) <> @storage::text;

-- name: ForgetNodes :execrows
-- The nodes of the cluster Iglu leaves; the sampler finds the new one's.
DELETE FROM capacity_nodes;

-- name: ForgetStorageChecks :exec
-- Nothing at the new site was found encrypted by a check of the old one.
DELETE FROM storage_checks;

-- name: LastAuditEvent :one
SELECT coalesce(max(ts), 'epoch')::timestamptz AS ts FROM audit_events;

-- name: TemplateContainers :many
-- The containers new igloos are cloned from.
SELECT id, version, vmid FROM templates WHERE status = 'current' ORDER BY id, version;
