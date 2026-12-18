-- +goose Up
-- Workspace origins (spec §20): each igloo is https://<short id>.<workspace
-- domain>/, so the short id becomes the spec's 12-character lowercase base32
-- (RFC 4648 alphabet), from the first 60 bits of the igloo's id.
-- +goose StatementBegin
CREATE FUNCTION iglu_short_id(id uuid) RETURNS text LANGUAGE sql IMMUTABLE STRICT PARALLEL SAFE AS $$
    SELECT string_agg(substr('abcdefghijklmnopqrstuvwxyz234567', substring(b FROM i * 5 + 1 FOR 5)::int + 1, 1), '' ORDER BY i)
    FROM (SELECT ('x' || substr(replace(id::text, '-', ''), 1, 15))::bit(60) AS b) AS bits, generate_series(0, 11) AS i
$$;
-- +goose StatementEnd
ALTER TABLE igloos DROP COLUMN short_id;
ALTER TABLE igloos ADD COLUMN short_id text GENERATED ALWAYS AS (iglu_short_id(id)) STORED UNIQUE;

-- One-time tickets from Open on the main origin to the workspace host: 30
-- seconds, bound to the person, their session, the igloo and the browser.
-- Only the SHA-256 of a ticket is kept.
CREATE TABLE workspace_tickets (
    hash         bytea       PRIMARY KEY,
    user_id      uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    session_hash bytea       NOT NULL REFERENCES sessions (id_hash) ON DELETE CASCADE,
    igloo_id     uuid        NOT NULL REFERENCES igloos (id) ON DELETE CASCADE,
    agent_hash   bytea       NOT NULL,
    expires_at   timestamptz NOT NULL
);

-- What the workspace host's cookie stands for, for at most 8 hours, and only
-- while the main session it came from lasts.
CREATE TABLE workspace_sessions (
    hash         bytea       PRIMARY KEY,
    user_id      uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    session_hash bytea       NOT NULL REFERENCES sessions (id_hash) ON DELETE CASCADE,
    igloo_id     uuid        NOT NULL REFERENCES igloos (id) ON DELETE CASCADE,
    expires_at   timestamptz NOT NULL
);
CREATE INDEX workspace_sessions_expires_at ON workspace_sessions (expires_at);

-- +goose Down
DROP TABLE workspace_sessions;
DROP TABLE workspace_tickets;
ALTER TABLE igloos DROP COLUMN short_id;
ALTER TABLE igloos ADD COLUMN short_id text GENERATED ALWAYS AS (substr(replace(id::text, '-', ''), 1, 8)) STORED UNIQUE;
DROP FUNCTION iglu_short_id(uuid);
