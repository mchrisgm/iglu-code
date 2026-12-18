-- name: UsedVMIDs :many
-- Container ids igloos already hold within a range.
SELECT vmid::int FROM igloos WHERE vmid BETWEEN @first::int AND @last::int ORDER BY vmid;

-- name: SetIglooVMID :execrows
-- Gives an igloo its container id, once.
UPDATE igloos SET vmid = @vmid::int WHERE id = @id AND vmid IS NULL;

-- name: IgloosWithContainers :many
-- Igloos that should have a container on Proxmox.
SELECT id, vmid::int AS vmid, status, owner_id FROM igloos
WHERE vmid IS NOT NULL AND status NOT IN ('queued', 'archived', 'error');

-- name: StuckIgloos :many
-- Igloos in a transitional state since before a time.
SELECT id, status, owner_id FROM igloos
WHERE status IN ('creating', 'starting', 'configuring', 'cloning', 'stopping', 'saving', 'restoring', 'deleting')
  AND status_at < @before;

-- name: MarkIglooError :execrows
-- Puts an igloo in error with a readable reason, unless its status moved on.
UPDATE igloos SET status = 'error', error = @error, status_detail = '', status_at = now()
WHERE id = @id AND status = @expected_status;

-- name: InsertIglooEvent :exec
INSERT INTO igloo_events (igloo_id, kind, data_json) VALUES (@igloo_id, @kind, @data_json);

-- name: UpsertIglooOrphan :exec
INSERT INTO igloo_orphans (vmid, node, name, tags) VALUES (@vmid, @node, @name, @tags)
ON CONFLICT (vmid) DO UPDATE SET node = EXCLUDED.node, name = EXCLUDED.name, tags = EXCLUDED.tags, last_seen = now();

-- name: DeleteIglooOrphansExcept :exec
-- Forgets orphans that are gone from the cluster or now belong to an igloo.
DELETE FROM igloo_orphans WHERE NOT (vmid = ANY(coalesce(@vmids::int[], '{}')));

-- name: IglooOrphans :many
SELECT vmid, node, name, tags, first_seen, last_seen FROM igloo_orphans ORDER BY vmid;
