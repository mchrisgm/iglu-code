-- name: InsertNotifications :execrows
-- One notice to each listed person who has not muted its kind; critical
-- notices ignore mutes (spec §22).
INSERT INTO notifications (user_id, kind, title, body, link, severity)
SELECT u.id, @kind, @title, @body, @link, @severity
FROM users u
WHERE u.id = ANY(@user_ids::uuid[]) AND u.status = 'active'
  AND (@severity = 'critical' OR NOT EXISTS (
        SELECT 1 FROM notification_mutes m WHERE m.user_id = u.id AND m.kind = @kind));

-- name: NotificationsOf :many
-- A person's notices, newest first, before a given one for paging.
SELECT n.id, n.kind, n.title, n.body, n.link, n.severity, n.created_at, n.read_at
FROM notifications n
WHERE n.user_id = @user_id
  AND (sqlc.narg(before)::uuid IS NULL
       OR (n.created_at, n.id) < (SELECT b.created_at, b.id FROM notifications b WHERE b.id = sqlc.narg(before)::uuid))
ORDER BY n.created_at DESC, n.id DESC
LIMIT @max_rows;

-- name: UnreadNotifications :one
SELECT count(*) FROM notifications WHERE user_id = $1 AND read_at IS NULL;

-- name: MarkNotificationsRead :execrows
-- Marks the listed notices read, or all of them when none are listed.
UPDATE notifications SET read_at = now()
WHERE user_id = @user_id AND read_at IS NULL
  AND (cardinality(@ids::uuid[]) = 0 OR id = ANY(@ids::uuid[]));

-- name: NotificationMutes :many
SELECT kind FROM notification_mutes WHERE user_id = $1 ORDER BY kind;

-- name: MuteNotifications :exec
INSERT INTO notification_mutes (user_id, kind) VALUES ($1, $2) ON CONFLICT DO NOTHING;

-- name: UnmuteNotifications :exec
DELETE FROM notification_mutes WHERE user_id = $1 AND kind = $2;

-- name: OwnersOfGroupsOf :many
-- The active owners of the groups a person belongs to, apart from them.
SELECT DISTINCT o.user_id
FROM group_owners o JOIN users u ON u.id = o.user_id AND u.status = 'active'
WHERE o.user_id <> @user_id::uuid AND o.group_id IN (SELECT member_groups_of(@user_id::uuid));

-- name: ClaimReminder :execrows
-- Records that a timed notice is being sent; 0 rows means it was sent before.
INSERT INTO notification_reminders (key) VALUES ($1) ON CONFLICT DO NOTHING;

-- name: ForgetReminder :exec
-- What the notice warned of does not come: it is sent again when it does.
DELETE FROM notification_reminders WHERE key = $1;

-- name: ReminderSentAt :one
SELECT sent_at FROM notification_reminders WHERE key = $1;

-- name: ExpiringAssignments :many
-- Role assignments that end within the window, with who holds and who gave them.
SELECT a.id, r.name AS role_name, a.principal_type, a.principal_id, a.created_by, a.expires_at::timestamptz AS expires_at
FROM role_assignments a JOIN roles r ON r.id = a.role_id
WHERE a.expires_at > @now::timestamptz AND a.expires_at <= @until::timestamptz
ORDER BY a.expires_at, a.id;

-- name: EndingGrants :many
-- Temporary grants that end within the window.
SELECT g.id, g.user_id, g.field, g.value, g.expires_at
FROM grants g
WHERE g.expires_at > @now::timestamptz AND g.expires_at <= @until::timestamptz
ORDER BY g.expires_at, g.id;

-- name: OpenRequestsWithOwners :many
-- Open access requests whose requester has an active group owner other than
-- themselves: those go to helpdesk only after two business days (spec §5.5).
SELECT r.id, r.user_id, u.display_name AS user_name, r.field, r.value, r.days, r.created_at
FROM access_requests r JOIN users u ON u.id = r.user_id
WHERE r.status = 'pending'
  AND EXISTS (SELECT 1 FROM group_owners o JOIN users ou ON ou.id = o.user_id AND ou.status = 'active'
              WHERE o.user_id <> r.user_id AND o.group_id IN (SELECT member_groups_of(r.user_id)))
ORDER BY r.created_at, r.id;
