-- name: PutShare :one
-- Sharing again with the same person starts the share anew.
INSERT INTO shares (igloo_id, grantee_user_id, message, created_by, created_at, expires_at)
VALUES (@igloo_id, @grantee_user_id, @message, @created_by, @created_at, @expires_at)
ON CONFLICT (igloo_id, grantee_user_id) DO UPDATE SET message = excluded.message, created_by = excluded.created_by,
    created_at = excluded.created_at, expires_at = excluded.expires_at
RETURNING *;

-- name: SharesOfIgloo :many
SELECT s.id, s.grantee_user_id, u.display_name, s.message, s.created_at, s.expires_at, s.last_viewed_at
FROM shares s JOIN users u ON u.id = s.grantee_user_id
WHERE s.igloo_id = @igloo_id AND s.expires_at > @now ORDER BY lower(u.display_name), s.id;

-- name: SharesWith :many
-- What others share with this person, or the one share @id of those. Whether
-- they may open each now is more than this says.
SELECT s.id, s.message, s.created_at, s.expires_at, sqlc.embed(i), u.display_name AS owner_name
FROM shares s JOIN igloos i ON i.id = s.igloo_id JOIN users u ON u.id = i.owner_id
WHERE s.grantee_user_id = @grantee AND s.expires_at > @now AND u.status = 'active' AND i.owner_id <> @grantee AND i.status <> 'deleting'
  AND (sqlc.narg(id)::uuid IS NULL OR s.id = sqlc.narg(id)) ORDER BY lower(i.name), s.id;

-- name: MarkShareViewed :exec
UPDATE shares SET last_viewed_at = @now WHERE id = @id;

-- name: DeleteShare :one
DELETE FROM shares WHERE id = @id AND igloo_id = @igloo_id RETURNING *;

-- name: DeleteEndedShares :many
-- Shares past their end, and those by or with someone suspended (spec §4).
DELETE FROM shares WHERE id IN (
    SELECT s.id FROM shares s JOIN igloos i ON i.id = s.igloo_id JOIN users o ON o.id = i.owner_id JOIN users g ON g.id = s.grantee_user_id
    WHERE s.expires_at <= @now OR o.status <> 'active' OR g.status <> 'active')
RETURNING id, igloo_id, grantee_user_id, (expires_at <= @now)::boolean AS expired;

-- name: SharesBy :many
-- The igloos of these people that are shared, with whom.
SELECT i.id, i.name, i.owner_id, array_agg(s.grantee_user_id)::uuid[] AS people
FROM shares s JOIN igloos i ON i.id = s.igloo_id
WHERE i.owner_id = ANY(@owners::uuid[]) AND s.expires_at > now() GROUP BY i.id ORDER BY i.id;

-- name: PutSupportSession :one
-- Asking again while a session lasts starts it anew, with the new reason.
INSERT INTO support_sessions (igloo_id, user_id, level, reason, security_investigation, created_at, expires_at)
VALUES (@igloo_id, @user_id, @level, @reason, @security_investigation, @created_at, @expires_at)
ON CONFLICT (igloo_id, user_id, level) DO UPDATE SET reason = excluded.reason, security_investigation = excluded.security_investigation,
    created_at = excluded.created_at, expires_at = excluded.expires_at
RETURNING *;

-- name: SupportSessionsOf :many
-- A person's support sessions in force, or the one @id of those.
SELECT s.id, s.level, s.reason, s.created_at, s.expires_at, sqlc.embed(i), u.display_name AS owner_name
FROM support_sessions s JOIN igloos i ON i.id = s.igloo_id JOIN users u ON u.id = i.owner_id
WHERE s.user_id = @user_id AND s.expires_at > @now AND i.status <> 'deleting'
  AND (sqlc.narg(id)::uuid IS NULL OR s.id = sqlc.narg(id)) ORDER BY lower(i.name), s.id;

-- name: SupportWorkspaceOpen :one
SELECT EXISTS (SELECT 1 FROM support_sessions WHERE igloo_id = @igloo_id AND user_id = @user_id AND level = 'workspace' AND expires_at > @now);

-- name: SupportInside :many
-- Who has support access to an igloo's workspace now.
SELECT s.user_id, u.display_name, i.apps_json
FROM support_sessions s JOIN users u ON u.id = s.user_id JOIN igloos i ON i.id = s.igloo_id
WHERE s.igloo_id = @igloo_id AND s.level = 'workspace' AND s.expires_at > @now ORDER BY s.user_id;

-- name: EndSupportSession :one
DELETE FROM support_sessions WHERE id = @id AND user_id = @user_id RETURNING *;

-- name: DeleteEndedSupportSessions :many
DELETE FROM support_sessions WHERE expires_at <= @now RETURNING *;

-- name: EndIglooSharing :exec
-- Its new owner shares an igloo anew, and support staff ask again (spec §25.2).
WITH support AS (DELETE FROM support_sessions WHERE support_sessions.igloo_id = @igloo_id)
DELETE FROM shares WHERE shares.igloo_id = @igloo_id;
