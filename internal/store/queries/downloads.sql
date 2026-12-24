-- name: DLPPatterns :many
SELECT * FROM dlp_patterns ORDER BY lower(name);

-- name: DLPPattern :one
SELECT * FROM dlp_patterns WHERE id = @id;

-- name: InsertDLPPattern :one
INSERT INTO dlp_patterns (id, name, description, regex)
VALUES (@id, @name, @description, @regex)
RETURNING id;

-- name: UpdateDLPPattern :one
-- Changes a pattern only at the version the caller read.
UPDATE dlp_patterns SET name = @name, description = @description, regex = @regex,
    version = version + 1, updated_at = now()
WHERE id = @id AND version = @version
RETURNING id;

-- name: InsertDownloadRequest :one
INSERT INTO download_requests (id, igloo_id, igloo_name, requester_id, justification, files, total_bytes, checks, rules,
    group_ids, approvals_needed, expires_at, site_id, site_name, kind, status, staged)
VALUES (@id, @igloo_id, @igloo_name, @requester_id, @justification, @files, @total_bytes, @checks, @rules,
    @group_ids, @approvals_needed, @expires_at, sqlc.narg(site_id), @site_name, @kind, @status, @kind <> 'duplicate')
RETURNING *;

-- name: DownloadRequest :one
SELECT sqlc.embed(r), u.display_name AS requester_name
FROM download_requests r JOIN users u ON u.id = r.requester_id WHERE r.id = @id;

-- name: DownloadRequestsOf :many
-- A person's own requests to take files out, newest first.
SELECT sqlc.embed(r), u.display_name AS requester_name
FROM download_requests_brief r JOIN users u ON u.id = r.requester_id
WHERE r.requester_id = @requester_id AND r.kind <> 'duplicate' ORDER BY r.created_at DESC LIMIT 200;

-- name: DownloadApproverCandidates :many
-- The active people a download request's approver rules name, never its
-- requester (spec §16.2 step 5).
SELECT u.id FROM users u
WHERE u.status = 'active' AND u.id <> @requester_id AND (
       (@line_manager::bool AND u.id = (SELECT m.manager_user_id FROM users m WHERE m.id = @requester_id))
    OR u.id IN (SELECT o.user_id FROM group_owners o WHERE o.group_id = ANY(@owner_groups::uuid[]))
    OR u.id IN (SELECT gm.user_id FROM group_members gm
                WHERE gm.group_id = ANY(@member_groups::uuid[]) AND (gm.expires_at IS NULL OR gm.expires_at > now()))
    OR u.id IN (SELECT i.user_id FROM group_external_links l
                JOIN external_groups e ON e.provider = l.provider AND e.group_id = l.group_ref
                JOIN identities i ON i.provider = e.provider AND i.subject = e.subject AND i.status = 'active'
                WHERE l.group_id = ANY(@member_groups::uuid[]))
    OR u.id = ANY(@user_ids::uuid[])
    OR u.id IN (SELECT i.user_id FROM identities i
                WHERE i.provider = (SELECT company_provider()) AND i.status = 'active' AND lower(i.login) = ANY(@logins::text[])));

-- name: RoleIDsByName :many
SELECT id FROM roles WHERE name = ANY(@names::text[]);

-- name: AddDownloadApprovers :exec
INSERT INTO download_approvers (request_id, user_id)
SELECT @request_id, unnest(@user_ids::uuid[]) ON CONFLICT DO NOTHING;

-- name: AutoApproveDownload :exec
UPDATE download_requests SET status = 'approved', auto_approved = true, decided_at = now(),
    link_expires_at = @link_expires_at, uses_left = @uses_left
WHERE id = @id;

-- name: IsDownloadApprover :one
SELECT EXISTS (SELECT 1 FROM download_approvers WHERE request_id = @request_id AND user_id = @user_id);

-- name: DownloadApprovals :many
-- The requests a person may decide, waiting ones first (My approvals): those
-- that name them and, with @any_request (downloads.approve_any), other
-- people's that wait or that they decided.
SELECT sqlc.embed(r), u.display_name AS requester_name, x.named, x.decided_by_me
FROM download_requests_brief r
JOIN users u ON u.id = r.requester_id
CROSS JOIN LATERAL (SELECT
    EXISTS (SELECT 1 FROM download_approvers a WHERE a.request_id = r.id AND a.user_id = @user_id) AS named,
    EXISTS (SELECT 1 FROM download_decisions d WHERE d.request_id = r.id AND d.approver_id = @user_id) AS decided_by_me) x
WHERE r.status NOT IN ('preparing', 'failed')
  AND (x.named OR (@any_request::bool AND r.requester_id <> @user_id AND (r.status = 'pending' OR x.decided_by_me)))
ORDER BY (r.status = 'pending') DESC, r.created_at DESC
LIMIT 200;

-- name: LockDownloadRequest :one
SELECT * FROM download_requests WHERE id = @id FOR UPDATE;

-- name: InsertDownloadDecision :execrows
INSERT INTO download_decisions (request_id, approver_id, approve, comment)
VALUES (@request_id, @approver_id, @approve, @comment)
ON CONFLICT DO NOTHING;

-- name: CountDownloadApprovals :one
SELECT count(*) FROM download_decisions WHERE request_id = @request_id AND approve;

-- name: DecideDownload :exec
UPDATE download_requests SET status = @status, decided_at = now(), link_expires_at = sqlc.narg(link_expires_at), uses_left = sqlc.narg(uses_left)
WHERE id = @id;

-- name: DownloadDecisions :many
SELECT d.approver_id, u.display_name AS approver_name, d.approve, d.comment, d.decided_at
FROM download_decisions d JOIN users u ON u.id = d.approver_id
WHERE d.request_id = @request_id ORDER BY d.decided_at;

-- name: TakeDownload :one
-- Uses the link once: the requester's own, approved, unexpired, with uses left.
-- A request to publish on a site gives no link.
UPDATE download_requests SET uses_left = uses_left - 1
WHERE id = @id AND site_id IS NULL AND requester_id = @requester_id AND status = 'approved' AND staged
  AND link_expires_at > @now AND uses_left > 0
RETURNING *;

-- name: ExpireDownloadRequests :many
-- Pending requests past their time, what a suspended person asked for or
-- was given (spec §4), and requests to duplicate an igloo that is no longer
-- the requester's, marked expired.
UPDATE download_requests r SET status = 'expired', decided_at = coalesce(r.decided_at, @now)
FROM users u
WHERE u.id = r.requester_id AND (
       (r.status = 'pending' AND (r.expires_at <= @now OR u.status = 'suspended'))
    OR (r.status = 'pending' AND r.kind = 'duplicate' AND NOT EXISTS (
          SELECT 1 FROM igloos i WHERE i.id = r.igloo_id AND i.owner_id = r.requester_id AND i.status <> 'deleting'))
    OR (r.status = 'preparing' AND u.status = 'suspended')
    OR (r.status = 'approved' AND (r.staged OR r.kind = 'duplicate' AND r.uses_left > 0) AND u.status = 'suspended'))
RETURNING r.id, r.requester_id, r.igloo_id, r.igloo_name, r.site_name, r.kind, (u.status = 'suspended')::bool AS suspended,
          (r.kind = 'duplicate' AND r.expires_at > @now)::bool AS gone;

-- name: SpentDownloads :many
-- Staged files no one may take any more: used up, expired, or rejected 7 days ago.
SELECT id FROM download_requests
WHERE staged AND (
       status IN ('expired', 'failed')
    OR (status = 'approved' AND (uses_left = 0 OR link_expires_at <= @now::timestamptz))
    OR (status = 'rejected' AND decided_at <= @rejected_before::timestamptz));

-- name: ReplaceSiteRequests :exec
-- A newer request to publish a site takes the place of one still waiting.
UPDATE download_requests SET status = 'expired', decided_at = @now WHERE site_id = @site_id AND status = 'pending';

-- name: WaitingSiteRequest :one
SELECT id, created_at, expires_at, file_count FROM download_requests WHERE site_id = @site_id AND status = 'pending' ORDER BY created_at DESC LIMIT 1;

-- name: UnpublishedSiteRequests :many
-- Approved requests whose files are not on their site yet.
SELECT id FROM download_requests
WHERE site_id IS NOT NULL AND status = 'approved' AND staged AND uses_left > 0 AND link_expires_at > @now
ORDER BY decided_at;

-- name: TakeSiteRequest :execrows
-- Uses an approved request to publish: once, in the transaction that publishes.
UPDATE download_requests SET uses_left = 0
WHERE id = @id AND site_id = @site_id AND status = 'approved' AND staged AND uses_left > 0;

-- name: UnstageDownload :exec
UPDATE download_requests SET staged = false WHERE id = @id;

-- name: DownloadReport :many
-- Requests since a time by the groups that set approval (spec §16.3):
-- counts, approvals and the median time an approver took. A request with
-- no such group counts under a null group.
SELECT g.id::uuid AS group_id, coalesce(gr.name, '')::text AS group_name,
       count(*) AS requests,
       count(*) FILTER (WHERE r.status = 'approved') AS approved,
       count(*) FILTER (WHERE r.status = 'rejected') AS rejected,
       count(*) FILTER (WHERE r.status = 'expired') AS expired,
       count(*) FILTER (WHERE r.auto_approved) AS auto_approved,
       coalesce(percentile_cont(0.5) WITHIN GROUP (ORDER BY extract(epoch FROM r.decided_at - r.created_at))
           FILTER (WHERE r.status = 'approved' AND NOT r.auto_approved), 0)::float8 AS median_seconds
FROM download_requests r
CROSS JOIN LATERAL unnest(CASE WHEN cardinality(r.group_ids) = 0 THEN ARRAY[NULL::uuid] ELSE r.group_ids END) AS g(id)
LEFT JOIN groups gr ON gr.id = g.id
WHERE r.created_at >= @since AND r.kind <> 'duplicate' AND r.status NOT IN ('preparing', 'failed')
GROUP BY g.id, gr.name
ORDER BY count(*) DESC, gr.name;

-- name: DuplicateRequest :one
-- A person's request to duplicate an igloo that still counts: waiting, or
-- approved and not used.
SELECT sqlc.embed(r), u.display_name AS requester_name
FROM download_requests r JOIN users u ON u.id = r.requester_id
WHERE r.kind = 'duplicate' AND r.igloo_id = @igloo_id AND r.requester_id = @requester_id
  AND (r.status = 'pending' AND r.expires_at > @now OR r.status = 'approved' AND r.uses_left > 0 AND r.link_expires_at > @now)
ORDER BY r.created_at DESC LIMIT 1;

-- name: UseDuplicateApproval :execrows
-- Uses an approval once, in the transaction that makes the duplicate.
UPDATE download_requests SET uses_left = 0
WHERE id = (SELECT d.id FROM download_requests d
            WHERE d.kind = 'duplicate' AND d.igloo_id = @igloo_id AND d.requester_id = @requester_id
              AND d.status = 'approved' AND d.uses_left > 0 AND d.link_expires_at > @now
            ORDER BY d.link_expires_at LIMIT 1 FOR UPDATE);

-- name: OpenWorkExport :one
-- How far a person's export of this igloo's work is, when it is not over, or
-- that of any igloo while it is made, unless they may have several made.
SELECT status FROM download_requests
WHERE kind = 'work' AND requester_id = @requester_id
  AND (status = 'preparing' AND NOT @several::boolean
    OR igloo_id = @igloo_id AND (status IN ('preparing', 'pending') OR status = 'approved' AND staged AND uses_left > 0 AND link_expires_at > @now))
ORDER BY created_at DESC LIMIT 1;

-- name: KeepWorkExport :execrows
-- The server that makes an export says that it goes on, and how far it is.
UPDATE download_requests SET expires_at = @expires_at, total_bytes = @total_bytes WHERE id = @id AND status = 'preparing';

-- name: FinishWorkExport :execrows
-- The archive is made, or could not be.
UPDATE download_requests SET status = @status, files = @files, total_bytes = @total_bytes, checks = @checks, expires_at = @expires_at, staged = @staged,
    decided_at = sqlc.narg(decided_at), link_expires_at = sqlc.narg(link_expires_at), uses_left = sqlc.narg(uses_left)
WHERE id = @id AND status = 'preparing';

-- name: LostWorkExports :many
-- Exports that no server is making any more.
SELECT id FROM download_requests WHERE status = 'preparing' AND expires_at <= @now;

-- name: LockDownloadsOf :exec
-- One request of a person's is stored at a time, until the transaction ends.
SELECT pg_advisory_xact_lock(hashtextextended('downloads:' || @requester_id::text, 0));

-- name: HeldDownloads :one
-- A person's download requests that wait, and the bytes of all whose files are
-- kept: a rejected one's are, for 7 days. A site's request is replaced by the
-- next, and an export of a work folder has a limit of its own.
SELECT count(*) FILTER (WHERE status = 'pending') AS waiting, coalesce(sum(total_bytes), 0)::bigint AS bytes
FROM download_requests
WHERE requester_id = @requester_id AND kind = 'files' AND site_id IS NULL AND staged
  AND (status IN ('pending', 'rejected') OR status = 'approved' AND uses_left > 0 AND link_expires_at > @now::timestamptz);
