-- name: InsertChangeRequest :one
INSERT INTO change_requests (author_id, author_provider, kind, target_id, operation, method, path, body,
                             before_json, after_json, reason, status, mode, expires_at, applied_at)
VALUES (@author_id, @author_provider, @kind, @target_id, @operation, @method, @path, @body,
        @before_json, @after_json, @reason, @status, @mode, @expires_at,
        CASE WHEN @status::text = 'applied' THEN now() END)
RETURNING id;

-- name: ChangeRequest :one
SELECT sqlc.embed(c), coalesce(a.display_name, '')::text AS author_name, coalesce(d.display_name, '')::text AS decider_name
FROM change_requests c
LEFT JOIN users a ON a.id = c.author_id
LEFT JOIN users d ON d.id = c.decided_by
WHERE c.id = $1;

-- name: LockChangeRequest :one
-- The row as it stands, held until the transaction ends, so two decisions
-- on one request cannot both go through.
SELECT * FROM change_requests WHERE id = $1 FOR UPDATE;

-- name: ChangeRequests :many
-- Newest first. A pending request past its time shows as pending until the
-- sweep marks it; deciding one checks the time itself.
SELECT sqlc.embed(c), coalesce(a.display_name, '')::text AS author_name, coalesce(d.display_name, '')::text AS decider_name
FROM change_requests c
LEFT JOIN users a ON a.id = c.author_id
LEFT JOIN users d ON d.id = c.decided_by
WHERE (sqlc.narg(author)::uuid IS NULL OR c.author_id = sqlc.narg(author)::uuid)
  AND (sqlc.narg(not_author)::uuid IS NULL OR c.author_id IS DISTINCT FROM sqlc.narg(not_author)::uuid)
  AND (sqlc.narg(status)::text IS NULL OR c.status = sqlc.narg(status)::text)
ORDER BY c.created_at DESC, c.id
LIMIT @page_size;

-- name: DecideChangeRequest :execrows
UPDATE change_requests
SET status = @status::text, decided_by = @decided_by, decided_at = now(), decision_comment = @decision_comment,
    applied_at = CASE WHEN @status::text = 'applied' THEN now() END,
    target_id = CASE WHEN @target_id::text <> '' THEN @target_id::text ELSE target_id END,
    after_json = CASE WHEN @status::text = 'applied' THEN @after_json ELSE after_json END
WHERE id = @id AND status = 'pending';

-- name: WithdrawChangeRequest :execrows
UPDATE change_requests SET status = 'withdrawn', decided_at = now()
WHERE id = @id AND author_id = @author_id AND status = 'pending';

-- name: MarkChangeRequestStale :exec
UPDATE change_requests SET stale_reason = @stale_reason WHERE id = @id AND status = 'pending';

-- name: MarkOtherChangeRequestsStale :execrows
-- The other open requests on an object that has just changed (§13.1).
UPDATE change_requests SET stale_reason = @stale_reason
WHERE kind = @kind AND target_id = @target_id AND target_id <> '' AND status = 'pending' AND id <> @keep AND stale_reason = '';

-- name: ExpireChangeRequests :many
UPDATE change_requests SET status = 'expired', decided_at = now()
WHERE status = 'pending' AND expires_at <= @at
RETURNING id, author_id, kind;

-- name: BootstrapEnded :one
SELECT EXISTS (SELECT 1 FROM change_approval_state)::bool;

-- name: EndBootstrap :exec
INSERT INTO change_approval_state DEFAULT VALUES ON CONFLICT DO NOTHING;

-- name: ChangeAuthor :one
-- Who a request's author is now, for running it in their name.
SELECT u.display_name, u.status,
       coalesce((SELECT i.login FROM identities i WHERE i.user_id = u.id AND i.provider = 'microsoft' AND i.status = 'active' LIMIT 1), '')::text AS microsoft_login
FROM users u WHERE u.id = $1;
