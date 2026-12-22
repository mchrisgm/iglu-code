-- name: AddCommandEvents :execrows
-- Stores a report of typed commands (spec §12.13).
INSERT INTO command_events (id, igloo_id, igloo_name, user_id, at, received_at, tty, cwd, exit_code, command)
SELECT t.id, @igloo_id, @igloo_name, @user_id, least(t.at, now()), now(), t.tty, t.cwd, t.exit_code, t.command
FROM (SELECT unnest(@ids::uuid[]) AS id, unnest(@ats::timestamptz[]) AS at, unnest(@ttys::text[]) AS tty,
             unnest(@cwds::text[]) AS cwd, unnest(@exit_codes::smallint[]) AS exit_code, unnest(@commands::text[]) AS command) t
ON CONFLICT DO NOTHING;

-- name: CommandsReceived :one
-- How many commands an igloo sent since a time.
SELECT count(*) FROM command_events WHERE igloo_id = @igloo_id AND received_at > @since;

-- name: CommandEvents :many
-- A command auditor's read (spec §12.13): one person's, one igloo's or both,
-- newest first, before another command.
SELECT e.*, u.display_name AS user_name
FROM command_events e JOIN users u ON u.id = e.user_id
WHERE (sqlc.narg(user_id)::uuid IS NULL OR e.user_id = sqlc.narg(user_id))
  AND (sqlc.narg(igloo_id)::uuid IS NULL OR e.igloo_id = sqlc.narg(igloo_id))
  AND e.at >= @from_at AND e.at < @to_at
  AND (sqlc.narg(before)::uuid IS NULL OR (e.at, e.id) < (SELECT b.at, b.id FROM command_events b WHERE b.id = sqlc.narg(before)))
ORDER BY e.at DESC, e.id DESC
LIMIT @max_rows;

-- name: PurgeCommandEvents :execrows
DELETE FROM command_events WHERE id IN (
    SELECT e.id FROM command_events e
    WHERE e.received_at < @before
      AND NOT EXISTS (SELECT 1 FROM igloos h WHERE h.legal_hold AND (h.id = e.igloo_id OR h.owner_id = e.user_id))
    LIMIT @max_rows);
