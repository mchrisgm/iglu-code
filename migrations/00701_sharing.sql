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

-- +goose Down
DELETE FROM barrier_suspensions WHERE kind = 'igloo';
ALTER TABLE barrier_suspensions DROP CONSTRAINT barrier_suspensions_kind_check;
ALTER TABLE barrier_suspensions ADD CONSTRAINT barrier_suspensions_kind_check CHECK (kind IN ('site', 'project', 'data_source'));
DROP TABLE support_sessions;
DROP TABLE shares;
