-- name: OpenCollabSession :one
-- The igloo's session, started now unless one is open.
INSERT INTO collab_sessions (igloo_id, started_at, ends_at) VALUES (@igloo_id, @now, @ends_at)
ON CONFLICT (igloo_id) DO UPDATE SET igloo_id = excluded.igloo_id RETURNING *;

-- name: PutCollabParticipant :exec
-- Inviting someone again sets their role and time anew; who is in stays in.
INSERT INTO collab_participants (session_id, user_id, role, invited_at, ends_at) VALUES (@session_id, @user_id, @role, @now, @ends_at)
ON CONFLICT (session_id, user_id) DO UPDATE SET role = excluded.role, invited_at = excluded.invited_at, ends_at = excluded.ends_at;

-- name: CollabSessions :many
-- The open sessions of an igloo, with a person or by id, and their igloos.
SELECT c.id, c.started_at, c.ends_at, sqlc.embed(i), o.display_name AS owner_name, (o.status = 'active')::boolean AS owner_active
FROM collab_sessions c JOIN igloos i ON i.id = c.igloo_id JOIN users o ON o.id = i.owner_id
WHERE c.ends_at > @now AND i.status <> 'deleting'
  AND (sqlc.narg(id)::uuid IS NULL OR c.id = sqlc.narg(id))
  AND (sqlc.narg(igloo_id)::uuid IS NULL OR c.igloo_id = sqlc.narg(igloo_id))
  AND (sqlc.narg(guest)::uuid IS NULL OR EXISTS (SELECT 1 FROM collab_participants p WHERE p.session_id = c.id AND p.user_id = sqlc.narg(guest) AND p.ends_at > @now))
ORDER BY c.started_at, c.id;

-- name: CollabParticipants :many
SELECT p.*, u.display_name FROM collab_participants p JOIN users u ON u.id = p.user_id
WHERE p.session_id = ANY(@sessions::uuid[]) AND p.ends_at > @now AND u.status = 'active' ORDER BY p.invited_at, p.user_id;

-- name: JoinCollabSession :one
UPDATE collab_participants SET joined_at = @now, seen_at = @now WHERE session_id = @session_id AND user_id = @user_id AND ends_at > @now AND joined_at IS NULL RETURNING *;

-- name: LeaveCollabSession :one
UPDATE collab_participants SET joined_at = NULL, seen_at = NULL WHERE session_id = @session_id AND user_id = @user_id AND joined_at IS NOT NULL RETURNING *;

-- name: DeleteCollabParticipant :one
DELETE FROM collab_participants WHERE session_id = @session_id AND user_id = @user_id RETURNING *;

-- name: SetCollabParticipant :one
UPDATE collab_participants SET role = @role, ends_at = @ends_at WHERE session_id = @session_id AND user_id = @user_id AND ends_at > @now RETURNING *;

-- name: CollabGuestSeen :exec
-- A guest has something of the igloo open. Written twice a minute at most.
UPDATE collab_participants SET seen_at = @now WHERE session_id = @session_id AND user_id = @user_id AND joined_at IS NOT NULL
  AND seen_at < @before;

-- name: IglooHasGuests :one
-- Whether somebody works in an igloo with its owner now, or in their place.
SELECT EXISTS (SELECT 1 FROM collab_participants p JOIN collab_sessions c ON c.id = p.session_id
WHERE c.igloo_id = @igloo_id AND p.joined_at IS NOT NULL AND p.ends_at > @now);

-- name: DeleteCollabSession :one
DELETE FROM collab_sessions WHERE id = @id RETURNING *;

-- name: StaleCollabGuests :many
-- Those who joined and have had nothing of the igloo open since @before.
UPDATE collab_participants SET joined_at = NULL, seen_at = NULL WHERE joined_at IS NOT NULL AND seen_at < @before
RETURNING session_id, user_id, role, (SELECT c.igloo_id FROM collab_sessions c WHERE c.id = session_id)::uuid AS igloo_id;

-- name: OverCollabGuests :many
-- Those whose time is over, and those suspended (spec §4).
DELETE FROM collab_participants WHERE collab_participants.ends_at <= @now OR user_id IN (SELECT u.id FROM users u WHERE u.status <> 'active')
RETURNING session_id, user_id, role, joined_at, (collab_participants.ends_at <= @now)::boolean AS expired, (SELECT c.igloo_id FROM collab_sessions c WHERE c.id = session_id)::uuid AS igloo_id;

-- name: OverCollabSessions :many
-- Sessions that are over: nobody is left in them, their time is up, their
-- igloo does not run any more, or their owner is suspended.
DELETE FROM collab_sessions WHERE id IN (
    SELECT c.id FROM collab_sessions c JOIN igloos i ON i.id = c.igloo_id JOIN users o ON o.id = i.owner_id
    WHERE c.ends_at <= @now OR o.status <> 'active' OR i.network_cut_at IS NOT NULL
      OR i.status IN ('stopping', 'stopped', 'saved', 'archived', 'quarantined', 'deleting', 'error')
      OR NOT EXISTS (SELECT 1 FROM collab_participants p WHERE p.session_id = c.id))
RETURNING id, igloo_id, (collab_sessions.ends_at <= @now)::boolean AS expired,
    (SELECT i.status IN ('running', 'saving', 'cloning', 'configuring') AND i.network_cut_at IS NULL FROM igloos i WHERE i.id = igloo_id)::boolean AS running;

-- name: CollabBy :many
-- The igloos that others may work in now, with whom, where one of these people is
-- the owner or a guest.
SELECT i.id, i.name, i.owner_id, array_agg(p.user_id ORDER BY p.invited_at, p.user_id)::uuid[] AS people
FROM collab_participants p JOIN collab_sessions c ON c.id = p.session_id JOIN igloos i ON i.id = c.igloo_id
WHERE p.ends_at > now() GROUP BY i.id HAVING i.owner_id = ANY(@people::uuid[]) OR array_agg(p.user_id) && @people::uuid[] ORDER BY i.id;

-- name: EndIglooCollab :exec
-- Its new owner invites people anew (spec §25.2).
DELETE FROM collab_sessions WHERE igloo_id = @igloo_id;

-- name: WithdrawCollabRequests :exec
-- The new owner of an igloo asks anew.
UPDATE collab_requests SET status = 'withdrawn', decided_at = now() WHERE igloo_id = @igloo_id AND status IN ('pending', 'approved');

-- name: PutCollabRequest :one
-- Asking again while a request waits changes it.
INSERT INTO collab_requests (igloo_id, requester_id, user_id, role, minutes, reason, status, created_at, decided_at)
VALUES (@igloo_id, @requester_id, @user_id, @role, @minutes, @reason, @status, @created_at, @decided_at)
ON CONFLICT (igloo_id, user_id) WHERE status = 'pending' DO UPDATE SET role = excluded.role, minutes = excluded.minutes, reason = excluded.reason
RETURNING *;

-- name: CollabRequest :one
SELECT * FROM collab_requests WHERE id = @id;

-- name: CollabRequestsOf :many
-- An igloo's requests that wait, and the approved ones still good.
SELECT q.*, u.display_name FROM collab_requests q JOIN users u ON u.id = q.user_id
WHERE q.igloo_id = @igloo_id AND (q.status = 'pending' OR q.status = 'approved' AND q.decided_at > @since) ORDER BY q.created_at DESC, q.id;

-- name: DecideCollabRequest :one
UPDATE collab_requests SET status = @status, decided_at = @now, decided_by = @decided_by WHERE collab_requests.id = @id AND collab_requests.status = 'pending'
RETURNING *, (SELECT u.display_name FROM users u WHERE u.id = collab_requests.user_id)::text AS display_name;
