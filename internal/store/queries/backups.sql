-- name: BackupCandidates :many
-- Igloos whose container a backup job may name (spec §15.3): every igloo
-- with a container on the cluster, except one being deleted, archived,
-- failed or quarantined (its disk is evidence, kept by its snapshots), and
-- practice igloos, which last a day (spec §29.3).
SELECT id, owner_id, vmid::int AS vmid
FROM igloos
WHERE vmid IS NOT NULL AND node <> '' AND NOT practice
  AND status IN ('starting', 'configuring', 'cloning', 'running', 'stopping', 'stopped', 'saving', 'saved', 'restoring', 'moving')
ORDER BY vmid;

-- name: ForgetAgent :exec
-- A restored disk holds no agent credentials (they are left out of every
-- backup), so the igloo enrols again as if new (spec §12.3, §15.3).
UPDATE igloos SET agent_token_hash = NULL, agent_control_sealed = NULL, agent_cert_fingerprint = ''
WHERE id = @id;

-- name: SetIglooRestoredFrom :exec
-- The igloo's disk now comes from a backup, so its next configure neither
-- clones nor copies work into it (spec §15.3).
UPDATE igloos SET restore_from = @volid, import_node = NULL WHERE id = @id;

-- name: IgloosAwaitingBackups :one
-- How many igloos not yet built are to be restored from one of these backups
-- (spec §15.3, "Restore as new igloo").
SELECT count(*) FROM igloos
WHERE restore_from = ANY(@volids::text[]) AND status IN ('waiting', 'queued', 'creating');

-- name: BackupCoverage :many
-- Admin → Backups (spec §15.3): the igloos a backup job may name, with whose
-- they are, and since when its container has been its own. Keep the filter in
-- step with BackupCandidates.
SELECT i.id, i.owner_id, i.name, u.display_name AS owner_name, i.node, i.vmid::int AS vmid, greatest(i.created_at, i.resumed_at)::timestamptz AS made_at
FROM igloos i JOIN users u ON u.id = i.owner_id
WHERE i.vmid IS NOT NULL AND i.node <> '' AND NOT i.practice
  AND i.status IN ('starting', 'configuring', 'cloning', 'running', 'stopping', 'stopped', 'saving', 'saved', 'restoring', 'moving')
ORDER BY u.display_name, i.name, i.id;
