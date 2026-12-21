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
    group_ids, approvals_needed, expires_at)
VALUES (@id, @igloo_id, @igloo_name, @requester_id, @justification, @files, @total_bytes, @checks, @rules,
    @group_ids, @approvals_needed, @expires_at)
RETURNING *;

-- name: DownloadRequest :one
SELECT sqlc.embed(r), u.display_name AS requester_name
FROM download_requests r JOIN users u ON u.id = r.requester_id WHERE r.id = @id;

-- name: DownloadRequestsOf :many
-- A person's own requests, newest first.
SELECT sqlc.embed(r), u.display_name AS requester_name
FROM download_requests r JOIN users u ON u.id = r.requester_id
WHERE r.requester_id = @requester_id ORDER BY r.created_at DESC LIMIT 200;

-- name: DownloadApproverCandidates :many
-- The active people a download request's approver rules name, never its
-- requester (spec §16.2 step 5).
SELECT u.id FROM users u
WHERE u.status = 'active' AND u.id <> @requester_id AND (
       (@line_manager::bool AND u.id = (SELECT m.manager_user_id FROM users m WHERE m.id = @requester_id))
    OR u.id IN (SELECT o.user_id FROM group_owners o WHERE o.group_id = ANY(@owner_groups::uuid[]))
    OR u.id IN (SELECT gm.user_id FROM group_members gm
                WHERE gm.group_id = ANY(@member_groups::uuid[]) AND (gm.expires_at IS NULL OR gm.expires_at > now()))
    OR u.id = ANY(@user_ids::uuid[])
    OR u.id IN (SELECT i.user_id FROM identities i
                WHERE i.provider = 'microsoft' AND i.status = 'active' AND lower(i.login) = ANY(@logins::text[])));

-- name: DirectGroupsOf :many
SELECT group_id FROM group_members WHERE user_id = @user_id AND (expires_at IS NULL OR expires_at > now());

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
-- The requests a person may decide, waiting ones first (My approvals).
SELECT sqlc.embed(r), u.display_name AS requester_name,
       EXISTS (SELECT 1 FROM download_decisions d WHERE d.request_id = r.id AND d.approver_id = @user_id) AS decided_by_me
FROM download_requests r
JOIN download_approvers a ON a.request_id = r.id AND a.user_id = @user_id
JOIN users u ON u.id = r.requester_id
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
UPDATE download_requests SET uses_left = uses_left - 1
WHERE id = @id AND requester_id = @requester_id AND status = 'approved' AND staged
  AND link_expires_at > @now AND uses_left > 0
RETURNING *;

-- name: ExpireDownloadRequests :many
-- Pending requests past their time, marked expired.
UPDATE download_requests SET status = 'expired', decided_at = @now
WHERE status = 'pending' AND expires_at <= @now
RETURNING id, requester_id;

-- name: SpentDownloads :many
-- Staged files no one may take any more: used up, expired, or rejected 7 days ago.
SELECT id FROM download_requests
WHERE staged AND (
       status = 'expired'
    OR (status = 'approved' AND (uses_left = 0 OR link_expires_at <= @now::timestamptz))
    OR (status = 'rejected' AND decided_at <= @rejected_before::timestamptz));

-- name: UnstageDownload :exec
UPDATE download_requests SET staged = false WHERE id = @id;
