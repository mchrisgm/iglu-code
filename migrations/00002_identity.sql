-- +goose Up
-- People, the provider accounts they sign in with, and their sessions (spec §4).
CREATE TABLE users (
    id            uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    display_name  text        NOT NULL,
    email         text,
    status        text        NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'suspended')),
    created_at    timestamptz NOT NULL DEFAULT now(),
    last_login_at timestamptz
);

-- One row per provider account. The subject is the provider's permanent id (the
-- Entra oid, the numeric GitHub user id), never a name that can be changed, and
-- an account belongs to one user only.
CREATE TABLE identities (
    provider  text        NOT NULL CHECK (provider IN ('microsoft', 'github')),
    subject   text        NOT NULL,
    user_id   uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    login     text        NOT NULL,
    status    text        NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'disabled')),
    linked_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (provider, subject)
);
CREATE INDEX identities_user_id ON identities (user_id);

-- Server-side sessions. Only the SHA-256 of the cookie value is stored, so a
-- copy of this table cannot be replayed as cookies.
CREATE TABLE sessions (
    id_hash       bytea       PRIMARY KEY,
    user_id       uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    auth_provider text        NOT NULL CHECK (auth_provider IN ('microsoft', 'github')),
    ip            inet,
    user_agent    text        NOT NULL,
    created_at    timestamptz NOT NULL,
    last_seen_at  timestamptz NOT NULL,
    expires_at    timestamptz NOT NULL
);
CREATE INDEX sessions_user_id ON sessions (user_id);
CREATE INDEX sessions_expires_at ON sessions (expires_at);

-- Promised in 00001: who last changed a setting is a user.
ALTER TABLE settings
    ADD CONSTRAINT settings_updated_by_fkey FOREIGN KEY (updated_by) REFERENCES users (id) ON DELETE SET NULL;

-- +goose Down
ALTER TABLE settings DROP CONSTRAINT settings_updated_by_fkey;
DROP TABLE sessions;
DROP TABLE identities;
DROP TABLE users;
