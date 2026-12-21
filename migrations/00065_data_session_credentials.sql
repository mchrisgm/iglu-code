-- +goose Up
-- A data credential kept for one session only (spec §8.2). Every server must
-- see it (§15.3), so it cannot stay in one server's memory. An unlogged table
-- is the nearest thing: it is never written to the WAL, so it is in no WAL
-- archive, base backup or replica, and it is emptied after a crash or a
-- failover. A row goes when its session row does: sign-out, revocation, the
-- sweep.
CREATE UNLOGGED TABLE data_session_credentials (
    user_id      uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    source_id    uuid        NOT NULL REFERENCES data_sources (id) ON DELETE CASCADE,
    session_hash bytea       NOT NULL REFERENCES sessions (id_hash) ON DELETE CASCADE,
    username     text        NOT NULL,
    secret_enc   bytea       NOT NULL,
    updated_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, source_id)
);
CREATE INDEX data_session_credentials_session ON data_session_credentials (session_hash);

-- +goose Down
DROP TABLE data_session_credentials;
