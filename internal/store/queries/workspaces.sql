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

-- name: DeleteEndedWorkspaceSessions :exec
-- App sessions that expired, whose igloo no longer runs (spec §12.15) or
-- whose person is not its owner and has no support access left (spec §20).
DELETE FROM workspace_sessions w USING igloos i
WHERE i.id = w.igloo_id AND (w.expires_at <= @now OR i.status IN ('stopping', 'stopped', 'saved', 'archived', 'quarantined', 'deleting')
  OR i.owner_id <> w.user_id AND NOT EXISTS (SELECT 1 FROM support_sessions s
    WHERE s.igloo_id = w.igloo_id AND s.user_id = w.user_id AND s.level = 'workspace' AND s.expires_at > @now));

-- name: DeleteSignInWorkspaceSessions :exec
-- The app sessions of a sign-in that is ending.
DELETE FROM workspace_sessions WHERE session_hash = @session_hash;

-- name: TakeWorkspaceSessionEnds :many
-- What a trigger kept of every app session deleted, for the audit log.
DELETE FROM workspace_session_ends RETURNING *;

-- name: WorkspaceSession :one
SELECT user_id, session_hash, igloo_id, expires_at, app FROM workspace_sessions WHERE hash = @hash AND expires_at > @now;

-- name: IglooByShortID :one
SELECT * FROM igloos WHERE short_id = @short_id;

-- name: MarkIglooActive :exec
-- Someone used the igloo's workspace (spec §20). Each instance writes at
-- most once a minute per igloo; a later time never goes back.
UPDATE igloos SET last_active_at = @at WHERE id = @id AND last_active_at < @at;
