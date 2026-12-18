-- name: InsertAccessRequest :one
INSERT INTO access_requests (user_id, field, value, justification, days)
VALUES ($1, $2, $3, $4, $5)
RETURNING id;

-- name: AccessRequestsOf :many
-- A person's requests, newest first, with the grant an approval made.
SELECT r.id, r.field, r.value, r.justification, r.days, r.status, r.note, r.created_at, r.decided_at,
       coalesce(d.display_name, '')::text AS decided_by, g.expires_at AS grant_expires_at
FROM access_requests r
LEFT JOIN users d ON d.id = r.decided_by
LEFT JOIN grants g ON g.request_id = r.id
WHERE r.user_id = $1
ORDER BY r.created_at DESC, r.id;

-- name: WithdrawAccessRequest :execrows
UPDATE access_requests SET status = 'withdrawn', decided_at = now()
WHERE id = $1 AND user_id = $2 AND status = 'pending';

-- name: PendingAccessRequests :many
-- Open requests by anyone but the decider, with whether the decider owns
-- one of the requester's groups and whether any active person other than
-- the requester does (spec §5.5: owners first, then helpdesk).
SELECT r.id, r.user_id, u.display_name AS user_name, r.field, r.value, r.justification, r.days, r.created_at,
       EXISTS (SELECT 1 FROM group_owners o
               WHERE o.user_id = @decider::uuid AND o.group_id IN (SELECT member_groups_of(r.user_id)))::bool AS decider_owns,
       EXISTS (SELECT 1 FROM group_owners o JOIN users ou ON ou.id = o.user_id AND ou.status = 'active'
               WHERE o.user_id <> r.user_id AND o.group_id IN (SELECT member_groups_of(r.user_id)))::bool AS has_owner
FROM access_requests r
JOIN users u ON u.id = r.user_id
WHERE r.status = 'pending' AND r.user_id <> @decider::uuid AND (sqlc.narg(id)::uuid IS NULL OR r.id = sqlc.narg(id)::uuid)
ORDER BY r.created_at, r.id;

-- name: DecideAccessRequest :execrows
-- Records a decision on a request that is still open.
UPDATE access_requests SET status = @status::text, decided_by = @decided_by, decided_at = now(), note = @note
WHERE id = @id AND status = 'pending';

-- name: InsertGrant :exec
INSERT INTO grants (user_id, request_id, field, value, granted_by, expires_at)
SELECT r.user_id, r.id, r.field, r.value, @granted_by, now() + make_interval(days => r.days)
FROM access_requests r WHERE r.id = @request_id;

-- name: ActiveGrantsOf :many
-- A person's temporary grants in force, oldest first (spec §5.3 step 3).
SELECT g.field, g.value, g.expires_at, r.justification
FROM grants g JOIN access_requests r ON r.id = g.request_id
WHERE g.user_id = $1 AND g.expires_at > now()
ORDER BY g.created_at, g.id;
