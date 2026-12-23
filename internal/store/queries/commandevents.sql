-- name: AddCommandEvents :execrows
-- Stores a report of typed commands (spec §12.13). The report says who typed
-- one in a terminal of their own (spec §12.19, §20), which counts only for
-- someone whom the audit log knows in the igloo; it is the owner's otherwise.
INSERT INTO command_events (id, igloo_id, igloo_name, user_id, session_user_id, at, received_at, tty, cwd, exit_code, command)
SELECT t.id, @igloo_id, @igloo_name, @user_id,
       (SELECT a.actor_user_id FROM audit_events a JOIN users u ON u.id = a.actor_user_id
        WHERE a.target_type = 'igloo' AND a.target_id = CAST(CAST(@igloo_id AS uuid) AS text) AND a.actor_user_id = t.typed_by
          AND a.action IN ('collab.join', 'support_access.start') AND a.outcome = 'success' AND a.ts > now() - interval '30 days' LIMIT 1),
       least(t.at, now()), now(), t.tty, t.cwd, t.exit_code, t.command
FROM (SELECT unnest(@ids::uuid[]) AS id, unnest(@ats::timestamptz[]) AS at, unnest(@ttys::text[]) AS tty,
             unnest(@cwds::text[]) AS cwd, unnest(@exit_codes::smallint[]) AS exit_code, unnest(@commands::text[]) AS command,
             unnest(@typed_by::uuid[]) AS typed_by) t
ON CONFLICT DO NOTHING;

-- name: CommandsReceived :one
-- How many commands an igloo sent since a time.
SELECT count(*) FROM command_events WHERE igloo_id = @igloo_id AND received_at > @since;

-- name: CommandEvents :many
-- A command auditor's read (spec §12.13): what one person typed, in one igloo
-- or both, newest first, before another command.
SELECT e.*, u.display_name AS owner_name, coalesce(t.display_name, u.display_name) AS user_name
FROM command_events e JOIN users u ON u.id = e.user_id LEFT JOIN users t ON t.id = e.session_user_id
WHERE (sqlc.narg(user_id)::uuid IS NULL OR (e.user_id = sqlc.narg(user_id) AND e.session_user_id IS NULL) OR e.session_user_id = sqlc.narg(user_id))
  AND (sqlc.narg(igloo_id)::uuid IS NULL OR e.igloo_id = sqlc.narg(igloo_id))
  AND e.at >= @from_at AND e.at < @to_at
  AND (sqlc.narg(before)::uuid IS NULL OR (e.at, e.id) < (SELECT b.at, b.id FROM command_events b WHERE b.id = sqlc.narg(before)))
ORDER BY e.at DESC, e.id DESC
LIMIT @max_rows;

-- name: PurgeCommandEvents :execrows
DELETE FROM command_events WHERE id IN (
    SELECT e.id FROM command_events e
    WHERE e.received_at < @before
      AND NOT EXISTS (SELECT 1 FROM igloos h WHERE h.legal_hold AND (h.id = e.igloo_id OR h.owner_id IN (e.user_id, e.session_user_id)))
    LIMIT @max_rows);

-- name: CommandIgloos :many
-- Igloos with recorded commands or desktops, by name. The table of commands is
-- big, so it takes each igloo's newest row by the (igloo_id, at) index instead
-- of reading them all.
WITH RECURSIVE newest AS (
    (SELECT e.igloo_id, e.igloo_name, e.user_id FROM command_events e ORDER BY e.igloo_id, e.at DESC, e.id DESC LIMIT 1)
    UNION ALL
    SELECT n.igloo_id, n.igloo_name, n.user_id FROM newest p CROSS JOIN LATERAL (
        SELECT e.igloo_id, e.igloo_name, e.user_id FROM command_events e WHERE e.igloo_id > p.igloo_id
        ORDER BY e.igloo_id, e.at DESC, e.id DESC LIMIT 1) n
), recorded AS (
    SELECT c.igloo_id, c.igloo_name, c.user_id FROM newest c
    UNION ALL (SELECT DISTINCT ON (d.igloo_id) d.igloo_id, d.igloo_name, d.owner_id FROM desktop_sessions d ORDER BY d.igloo_id, d.started_at DESC)
)
SELECT n.igloo_id, n.igloo_name, u.display_name AS owner_name
FROM recorded n JOIN users u ON u.id = n.user_id
WHERE strpos(lower(n.igloo_name), lower(@q::text)) > 0
  AND (sqlc.narg(user_id)::uuid IS NULL OR n.igloo_id IN (SELECT e.igloo_id FROM command_events e WHERE e.user_id = sqlc.narg(user_id) OR e.session_user_id = sqlc.narg(user_id)
       UNION SELECT d.igloo_id FROM desktop_sessions d WHERE sqlc.narg(user_id) IN (d.owner_id, d.user_id)))
ORDER BY n.igloo_name, n.igloo_id
LIMIT 50;

-- name: AskCommandExport :one
-- An officer asks to include a person's commands in one export; no row when
-- the person is unknown, or the officer already asked and waits or has a yes
-- to use.
INSERT INTO command_export_requests (subject_id, requested_by, reason)
SELECT u.id, @requested_by, @reason FROM users u
WHERE u.id = @subject_id AND NOT EXISTS (SELECT 1 FROM command_export_requests r
    WHERE r.subject_id = u.id AND r.requested_by = @requested_by AND r.approved AND r.used_at IS NULL AND r.decided_at > @valid_since)
ON CONFLICT DO NOTHING RETURNING id;

-- name: CommandExports :many
-- Requests with their people's names: all that wait, then the newest decided.
-- One person's and one officer's when given.
SELECT r.*, s.display_name AS subject_name, o.display_name AS requested_by_name, coalesce(d.display_name, '')::text AS decided_by_name
FROM command_export_requests r
JOIN users s ON s.id = r.subject_id
JOIN users o ON o.id = r.requested_by
LEFT JOIN users d ON d.id = r.decided_by
WHERE (sqlc.narg(id)::uuid IS NULL OR r.id = sqlc.narg(id))
  AND (sqlc.narg(subject_id)::uuid IS NULL OR r.subject_id = sqlc.narg(subject_id))
  AND (sqlc.narg(requested_by)::uuid IS NULL OR r.requested_by = sqlc.narg(requested_by))
ORDER BY (r.decided_at IS NULL) DESC, r.created_at DESC
LIMIT 50;

-- name: DecideCommandExport :execrows
-- Neither who asked nor whose commands they are decides.
UPDATE command_export_requests SET decided_by = @by, decided_at = now(), approved = @approved, comment = @comment
WHERE id = @id AND decided_at IS NULL AND @by NOT IN (requested_by, subject_id);

-- name: UseCommandExport :execrows
-- An approval covers one export.
UPDATE command_export_requests SET used_at = now() WHERE id = @id AND approved AND used_at IS NULL;
