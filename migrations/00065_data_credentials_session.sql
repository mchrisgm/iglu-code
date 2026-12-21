-- +goose Up
-- A credential kept for one session only is a row bound to that session, so
-- every server sees it (spec §8.2). It goes when the session row does:
-- sign-out, revocation, the sweep.
ALTER TABLE data_credentials ADD COLUMN session_hash bytea REFERENCES sessions (id_hash) ON DELETE CASCADE;
CREATE INDEX data_credentials_session ON data_credentials (session_hash) WHERE session_hash IS NOT NULL;

-- +goose Down
DELETE FROM data_credentials WHERE session_hash IS NOT NULL;
ALTER TABLE data_credentials DROP COLUMN session_hash;
