-- name: CodeQualityProfiles :many
SELECT * FROM code_quality_profiles ORDER BY lower(name);

-- name: CodeQualityProfile :one
SELECT * FROM code_quality_profiles WHERE id = @id;

-- name: InsertCodeQualityProfile :one
INSERT INTO code_quality_profiles (id, name, description, hooks, max_file_kb, ruff_toml, prettierrc)
VALUES (@id, @name, @description, @hooks, @max_file_kb, @ruff_toml, @prettierrc)
RETURNING id;

-- name: UpdateCodeQualityProfile :one
-- Changes a profile only at the version the caller read.
UPDATE code_quality_profiles SET name = @name, description = @description, hooks = @hooks,
    max_file_kb = @max_file_kb, ruff_toml = @ruff_toml, prettierrc = @prettierrc,
    version = version + 1, updated_at = now()
WHERE id = @id AND version = @version
RETURNING id;

-- name: RecordCodeQualityBlocks :exec
-- One igloo's count for a day, as its agent reports it. The agent's file
-- only grows, so a lower count (a restored disk) never lowers the record.
INSERT INTO code_quality_blocks (igloo_id, owner_id, day, blocks)
VALUES (@igloo_id, @owner_id, @day, @blocks)
ON CONFLICT (igloo_id, day) DO UPDATE SET blocks = GREATEST(code_quality_blocks.blocks, EXCLUDED.blocks);

-- name: CodeQualityBlocksByGroup :many
-- Blocked commits per week (Monday) and group of their owners since a day,
-- for the owners a role reaches (as RuntimeUseByGroup). A block counts in
-- every group its owner is in now.
SELECT g.id AS group_id, g.name AS group_name, date_trunc('week', b.day)::date AS week, sum(b.blocks)::bigint AS blocks
FROM code_quality_blocks b
JOIN users u ON u.id = b.owner_id
CROSS JOIN LATERAL member_groups_of(u.id) AS mg(group_id)
JOIN groups g ON g.id = mg.group_id
WHERE b.day >= @since::date AND b.blocks > 0
  AND (@everywhere::bool OR u.cost_centre = ANY(@cost_centres::text[])
       OR EXISTS (SELECT 1 FROM member_groups_of(u.id) AS m WHERE m = ANY(@groups::uuid[])))
GROUP BY g.id, g.name, week
ORDER BY week DESC, g.name, g.id;

-- name: NoteSecretScanEvent :one
-- Whether this finding is new: true once, on the first report.
WITH ins AS (
    INSERT INTO secret_scan_events (igloo_id, event_id, blocked) VALUES (@igloo_id, @event_id, @blocked)
    ON CONFLICT DO NOTHING RETURNING 1
)
SELECT EXISTS (SELECT 1 FROM ins) AS new;

-- name: PruneSecretScanEvents :exec
DELETE FROM secret_scan_events WHERE seen_at < now() - interval '30 days';
