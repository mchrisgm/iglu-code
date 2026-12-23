-- name: PutProblemDraft :one
-- A person's draft, in place of an earlier one. It gets a new id, so that a
-- page that still shows the earlier one cannot send this one.
INSERT INTO problem_reports (user_id, igloo_id, igloo_name, diagnostics)
VALUES (@user_id, @igloo_id, @igloo_name, @diagnostics)
ON CONFLICT (user_id) WHERE status = 'draft' DO UPDATE SET id = gen_random_uuid(), igloo_id = excluded.igloo_id,
    igloo_name = excluded.igloo_name, diagnostics = excluded.diagnostics, created_at = now()
RETURNING id;

-- name: OpenProblemsOf :one
SELECT count(*) FROM problem_reports WHERE user_id = @user_id AND status = 'open';

-- name: SendProblemReport :execrows
UPDATE problem_reports SET status = 'open', description = @description, sent_at = now()
WHERE id = @id AND user_id = @user_id AND status = 'draft';

-- name: ProblemReport :one
SELECT sqlc.embed(p), u.display_name AS user_name, coalesce(c.display_name, '')::text AS closer_name
FROM problem_reports p JOIN users u ON u.id = p.user_id LEFT JOIN users c ON c.id = p.closed_by
WHERE p.id = @id;

-- name: ProblemReports :many
-- Those that were sent, newest first and without their diagnostics: one
-- person's, or everyone's in a status.
SELECT p.id, p.user_id, p.igloo_id, p.igloo_name, p.description, p.status, p.sent_at, p.closed_at, p.closed_note,
    u.display_name AS user_name, coalesce(c.display_name, '')::text AS closer_name
FROM problem_reports p JOIN users u ON u.id = p.user_id LEFT JOIN users c ON c.id = p.closed_by
WHERE p.status <> 'draft' AND (sqlc.narg(user_id)::uuid IS NULL OR p.user_id = sqlc.narg(user_id)::uuid)
  AND (sqlc.narg(status)::text IS NULL OR p.status = sqlc.narg(status)::text)
ORDER BY p.sent_at DESC LIMIT @most;

-- name: CloseProblemReport :execrows
UPDATE problem_reports SET status = 'closed', closed_at = now(), closed_by = @closed_by, closed_note = @closed_note
WHERE id = @id AND status = 'open';

-- name: PurgeProblemDrafts :execrows
-- Drafts nobody sent, which the page tells their authors go within a day.
DELETE FROM problem_reports WHERE status = 'draft' AND created_at < now() - interval '1 day';

-- name: PurgeProblemDiagnostics :execrows
-- The diagnostics hold log lines, so they go as early as logs do, whether the
-- report is closed or not (spec §21.1).
UPDATE problem_reports SET diagnostics = '' WHERE id IN (
    SELECT p.id FROM problem_reports p WHERE p.created_at < @before AND p.diagnostics <> ''
      AND NOT EXISTS (SELECT 1 FROM igloos h WHERE h.legal_hold AND (h.id = p.igloo_id OR h.owner_id = p.user_id))
    LIMIT @max_rows);

-- name: PurgeProblemReports :execrows
DELETE FROM problem_reports WHERE id IN (
    SELECT p.id FROM problem_reports p WHERE p.status = 'closed' AND p.closed_at < @before
      AND NOT EXISTS (SELECT 1 FROM igloos h WHERE h.legal_hold AND (h.id = p.igloo_id OR h.owner_id = p.user_id))
    LIMIT @max_rows);
