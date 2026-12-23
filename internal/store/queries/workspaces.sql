-- name: InsertWorkspaceTicket :exec
INSERT INTO workspace_tickets (hash, user_id, session_hash, igloo_id, agent_hash, expires_at, app)
VALUES (@hash, @user_id, @session_hash, @igloo_id, @agent_hash, @expires_at, @app);

-- name: DeleteExpiredWorkspaceTickets :exec
DELETE FROM workspace_tickets WHERE expires_at <= @now;

-- name: BurnWorkspaceTicket :one
-- A ticket works once, before it expires (spec §20).
DELETE FROM workspace_tickets WHERE hash = @hash AND expires_at > @now
RETURNING user_id, session_hash, igloo_id, agent_hash, app;

-- name: InsertWorkspaceSession :exec
INSERT INTO workspace_sessions (hash, user_id, session_hash, igloo_id, expires_at, app, started_at, client_ip, user_agent)
VALUES (@hash, @user_id, @session_hash, @igloo_id, @expires_at, @app, @started_at, @client_ip, @user_agent);

-- name: EndStoppedWorkspaceSessions :exec
-- App sessions whose igloo no longer runs (spec §12.15). They stay until they
-- expire, for the page that says so.
UPDATE workspace_sessions w SET ended_at = @now FROM igloos i
WHERE i.id = w.igloo_id AND w.ended_at IS NULL AND i.status IN ('stopping', 'stopped', 'saved', 'archived', 'quarantined', 'deleting');

-- name: DeleteEndedWorkspaceSessions :exec
-- App sessions that expired, or whose person is not the igloo's owner and has
-- neither support access (spec §20) nor a place in its collaboration session
-- (spec §12.19) left.
DELETE FROM workspace_sessions w USING igloos i
WHERE i.id = w.igloo_id AND (w.expires_at <= @now
  OR i.owner_id <> w.user_id AND NOT EXISTS (SELECT 1 FROM support_sessions s
    WHERE s.igloo_id = w.igloo_id AND s.user_id = w.user_id AND s.level = 'workspace' AND s.expires_at > @now)
    AND NOT EXISTS (SELECT 1 FROM collab_participants p JOIN collab_sessions c ON c.id = p.session_id
      WHERE c.igloo_id = w.igloo_id AND p.user_id = w.user_id AND p.joined_at IS NOT NULL AND p.ends_at > @now));

-- name: DeleteSignInWorkspaceSessions :exec
-- The app sessions of a sign-in that is ending.
DELETE FROM workspace_sessions WHERE session_hash = @session_hash;

-- name: TakeWorkspaceSessionEnds :many
-- What a trigger kept of every app session deleted, for the audit log.
DELETE FROM workspace_session_ends RETURNING *;

-- name: WorkspaceSession :one
SELECT user_id, session_hash, igloo_id, expires_at, app, ended_at FROM workspace_sessions WHERE hash = @hash AND expires_at > @now;

-- name: IglooByShortID :one
SELECT * FROM igloos WHERE short_id = @short_id;

-- name: MarkIglooActive :exec
-- Counts as the igloo's last use for its idle stop, such as a job's end. A
-- later time never goes back.
UPDATE igloos SET last_active_at = @at WHERE id = @id AND last_active_at < @at;

-- name: MarkIglooUsed :exec
-- Someone used the igloo (spec §20). Each instance writes at most once a
-- minute per igloo. While a rule asks for it, the hour is kept too (§17.2).
WITH u AS (UPDATE igloos i SET last_active_at = @at WHERE i.id = @id AND i.last_active_at < @at RETURNING i.owner_id)
INSERT INTO active_hours (user_id, hour) SELECT u.owner_id, date_trunc('hour', @at::timestamptz) FROM u
WHERE EXISTS (SELECT 1 FROM anomaly_rules WHERE signal = 'out_of_hours' AND enabled) ON CONFLICT DO NOTHING;
