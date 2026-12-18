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
