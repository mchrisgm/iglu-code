-- name: InsertWorkspaceTicket :exec
INSERT INTO workspace_tickets (hash, user_id, session_hash, igloo_id, agent_hash, expires_at)
VALUES (@hash, @user_id, @session_hash, @igloo_id, @agent_hash, @expires_at);

-- name: DeleteExpiredWorkspaceTickets :exec
DELETE FROM workspace_tickets WHERE expires_at <= @now;

-- name: BurnWorkspaceTicket :one
-- A ticket works once, before it expires (spec §20).
DELETE FROM workspace_tickets WHERE hash = @hash AND expires_at > @now
RETURNING user_id, session_hash, igloo_id, agent_hash;

-- name: InsertWorkspaceSession :exec
INSERT INTO workspace_sessions (hash, user_id, session_hash, igloo_id, expires_at)
VALUES (@hash, @user_id, @session_hash, @igloo_id, @expires_at);

-- name: DeleteExpiredWorkspaceSessions :exec
DELETE FROM workspace_sessions WHERE expires_at <= @now;

-- name: WorkspaceSession :one
SELECT user_id, session_hash, igloo_id, expires_at FROM workspace_sessions WHERE hash = @hash AND expires_at > @now;

-- name: IglooByShortID :one
SELECT * FROM igloos WHERE short_id = @short_id;

-- name: MarkIglooActive :exec
-- Someone used the igloo's workspace (spec §20). Each instance writes at
-- most once a minute per igloo; a later time never goes back.
UPDATE igloos SET last_active_at = @at WHERE id = @id AND last_active_at < @at;
