-- +goose Up
-- Read-only shares of an igloo (spec §12.14) and support access to one (spec
-- §20). A share that is revoked or ends is deleted; the audit log keeps what
-- happened. Expand only.
CREATE TABLE shares (
    id              uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    igloo_id        uuid        NOT NULL REFERENCES igloos (id) ON DELETE CASCADE,
    grantee_user_id uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    mode            text        NOT NULL DEFAULT 'view' CHECK (mode = 'view'),
    message         text        NOT NULL DEFAULT '',
    created_by      uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    created_at      timestamptz NOT NULL,
    expires_at      timestamptz NOT NULL,
    last_viewed_at  timestamptz,
    UNIQUE (igloo_id, grantee_user_id)
);
CREATE INDEX shares_grantee ON shares (grantee_user_id);

CREATE TABLE support_sessions (
    id                     uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    igloo_id               uuid        NOT NULL REFERENCES igloos (id) ON DELETE CASCADE,
    user_id                uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    -- view shows files; workspace opens the igloo's apps too, once a second
    -- admin approved it.
    level                  text        NOT NULL CHECK (level IN ('view', 'workspace')),
    reason                 text        NOT NULL,
    security_investigation boolean     NOT NULL,
    created_at             timestamptz NOT NULL,
    expires_at             timestamptz NOT NULL CHECK (expires_at <= created_at + interval '2 hours'),
    UNIQUE (igloo_id, user_id, level)
);
CREATE INDEX support_sessions_user ON support_sessions (user_id);

-- A share is something a new barrier cuts off (spec §5.9).
ALTER TABLE barrier_suspensions DROP CONSTRAINT barrier_suspensions_kind_check;
ALTER TABLE barrier_suspensions ADD CONSTRAINT barrier_suspensions_kind_check CHECK (kind IN ('site', 'project', 'data_source', 'igloo'));

-- What ended an app session, as in 00606, and now also that the support
-- access it came with is over.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION workspace_session_ended() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO workspace_session_ends (user_id, igloo_id, app, started_at, expires_at, client_ip, user_agent, reason)
    SELECT OLD.user_id, OLD.igloo_id, OLD.app, OLD.started_at, OLD.expires_at, OLD.client_ip, OLD.user_agent,
        CASE WHEN i.id IS NULL THEN 'deleted' WHEN i.status IN ('stopping', 'stopped', 'saved', 'archived', 'quarantined', 'deleting') THEN 'stopped'
            WHEN i.owner_id <> OLD.user_id AND NOT EXISTS (SELECT 1 FROM support_sessions s
                WHERE s.igloo_id = OLD.igloo_id AND s.user_id = OLD.user_id AND s.level = 'workspace' AND s.expires_at > now()) THEN 'support_ended' ELSE '' END
    FROM (SELECT) AS one LEFT JOIN igloos i ON i.id = OLD.igloo_id;
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION workspace_session_ended() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO workspace_session_ends (user_id, igloo_id, app, started_at, expires_at, client_ip, user_agent, reason)
    SELECT OLD.user_id, OLD.igloo_id, OLD.app, OLD.started_at, OLD.expires_at, OLD.client_ip, OLD.user_agent,
        CASE WHEN i.id IS NULL THEN 'deleted' WHEN i.status IN ('stopping', 'stopped', 'saved', 'archived', 'quarantined', 'deleting') THEN 'stopped' ELSE '' END
    FROM (SELECT) AS one LEFT JOIN igloos i ON i.id = OLD.igloo_id;
    RETURN NULL;
END $$;
-- +goose StatementEnd
DELETE FROM barrier_suspensions WHERE kind = 'igloo';
ALTER TABLE barrier_suspensions DROP CONSTRAINT barrier_suspensions_kind_check;
ALTER TABLE barrier_suspensions ADD CONSTRAINT barrier_suspensions_kind_check CHECK (kind IN ('site', 'project', 'data_source'));
DROP TABLE support_sessions;
DROP TABLE shares;
