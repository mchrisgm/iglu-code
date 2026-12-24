-- name: InsertChangeRequest :one
INSERT INTO change_requests (author_id, author_provider, kind, target_id, operation, method, path, body,
                             before_json, after_json, reason, impact_json, status, mode, ticket_ref, expires_at, applied_at)
VALUES (@author_id, @author_provider, @kind, @target_id, @operation, @method, @path, @body,
        @before_json, @after_json, @reason, @impact_json, @status, @mode, @ticket_ref, @expires_at,
        CASE WHEN @status::text = 'applied' THEN now() END)
RETURNING id;

-- name: ChangeRequest :one
SELECT sqlc.embed(c), coalesce(a.display_name, '')::text AS author_name, coalesce(d.display_name, '')::text AS decider_name,
       coalesce(r.display_name, '')::text AS reviewer_name
FROM change_requests c
LEFT JOIN users a ON a.id = c.author_id
LEFT JOIN users d ON d.id = c.decided_by
LEFT JOIN users r ON r.id = c.reviewed_by
WHERE c.id = $1;

-- name: LockChangeRequest :one
-- The row as it stands, held until the transaction ends, so two decisions
-- on one request cannot both go through.
SELECT * FROM change_requests WHERE id = $1 FOR UPDATE;

-- name: ChangeRequests :many
-- Newest first. A pending request past its time shows as pending until the
-- sweep marks it; deciding one checks the time itself.
SELECT sqlc.embed(c), coalesce(a.display_name, '')::text AS author_name, coalesce(d.display_name, '')::text AS decider_name,
       coalesce(r.display_name, '')::text AS reviewer_name
FROM change_requests c
LEFT JOIN users a ON a.id = c.author_id
LEFT JOIN users d ON d.id = c.decided_by
LEFT JOIN users r ON r.id = c.reviewed_by
WHERE (sqlc.narg(author)::uuid IS NULL OR c.author_id = sqlc.narg(author)::uuid)
  AND (sqlc.narg(not_author)::uuid IS NULL OR c.author_id IS DISTINCT FROM sqlc.narg(not_author)::uuid)
  AND (sqlc.narg(status)::text IS NULL OR c.status = sqlc.narg(status)::text)
  -- Changes that applied without a second person and wait for one. Bootstrap
  -- changes join the queue once bootstrap mode has ended.
  AND (NOT @needs_review::bool OR (c.status = 'applied' AND c.reviewed_at IS NULL AND
       (c.mode = 'emergency' OR c.mode = 'bootstrap' AND EXISTS (SELECT 1 FROM change_approval_state))))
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
       coalesce((SELECT i.login FROM identities i WHERE i.user_id = u.id AND i.provider = (SELECT company_provider()) AND i.status = 'active' LIMIT 1), '')::text AS company_login
FROM users u WHERE u.id = $1;

-- name: ReviewChangeRequest :execrows
UPDATE change_requests SET reviewed_by = @reviewed_by, reviewed_at = now(), review_comment = @review_comment
WHERE id = @id AND status = 'applied' AND mode IN ('emergency', 'bootstrap') AND reviewed_at IS NULL;

-- name: UnreviewedEmergencies :many
-- Emergency changes nobody reviewed within a day (§13.1: alert daily).
SELECT id, author_id, kind, applied_at FROM change_requests
WHERE status = 'applied' AND mode = 'emergency' AND reviewed_at IS NULL AND applied_at <= @before
ORDER BY applied_at, id;

-- name: StampSettings :exec
-- Names the change request that set these values (D-009).
UPDATE settings SET change_request_id = @change_request_id WHERE key = ANY(@keys::text[]);

-- name: StampCeilings :exec
UPDATE setting_ceilings SET change_request_id = @change_request_id WHERE key = ANY(@keys::text[]);

-- name: StampRoleAssignment :exec
UPDATE role_assignments SET change_request_id = @change_request_id WHERE id::text = @id::text;

-- name: StampUsageRates :exec
UPDATE usage_rates SET change_request_id = @change_request_id WHERE id::text = @id::text;

-- name: ImpactPeople :many
-- Everyone a change could reach, for its impact analysis (spec §13.1).
SELECT id, display_name FROM users WHERE status = 'active' ORDER BY display_name, id;

-- name: ImpactGroups :many
SELECT id, name FROM groups ORDER BY name, id;

-- name: ImpactIgloos :many
-- Igloos that still hold settings, with their owners.
SELECT i.id, i.name, i.owner_id, i.status, i.settings_json, i.workspace_kind, u.display_name AS owner_name
FROM igloos i JOIN users u ON u.id = i.owner_id
WHERE i.status NOT IN ('archived', 'deleting')
ORDER BY i.name, i.id;

-- name: InsertObjectVersion :one
-- Keeps a copy of an object after an applied change (spec §13.2). The number
-- is the object's own version when it carries one, else the next.
INSERT INTO object_versions (object_type, object_id, version, json, change_request_id, applied_by)
SELECT @object_type::text, @object_id::text,
       GREATEST(CASE WHEN jsonb_typeof(sqlc.narg(json)::jsonb -> 'version') = 'number'
                     THEN (sqlc.narg(json)::jsonb ->> 'version')::numeric::integer ELSE 0 END,
                coalesce(max(v.version), 0) + 1),
       sqlc.narg(json)::jsonb, sqlc.narg(change_request_id)::uuid, sqlc.narg(applied_by)::uuid
FROM object_versions v WHERE v.object_type = @object_type::text AND v.object_id = @object_id::text
RETURNING version;

-- name: ObjectVersions :many
-- An object's history, newest first, with who applied each version.
SELECT v.version, (v.json IS NULL)::boolean AS deleted, v.change_request_id, v.applied_at,
       coalesce(u.display_name, '')::text AS applied_by_name
FROM object_versions v LEFT JOIN users u ON u.id = v.applied_by
WHERE v.object_type = @object_type AND v.object_id = @object_id
ORDER BY v.version DESC;

-- name: ObjectVersion :one
SELECT v.version, v.json, v.change_request_id, v.applied_at,
       coalesce(u.display_name, '')::text AS applied_by_name
FROM object_versions v LEFT JOIN users u ON u.id = v.applied_by
WHERE v.object_type = @object_type AND v.object_id = @object_id AND v.version = @version;
