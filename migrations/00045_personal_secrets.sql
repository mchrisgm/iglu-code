-- +goose Up
-- Personal secrets (spec §12.10): a person's own values, such as an API key,
-- for their igloos. The value is sealed with the keyring and never leaves
-- Iglu except to the person's igloos.
CREATE TABLE personal_secrets (
    id          uuid        PRIMARY KEY,
    user_id     uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name        text        NOT NULL CHECK (name ~ '^[A-Z][A-Z0-9_]{1,63}$'),
    value_enc   bytea       NOT NULL,
    description text        NOT NULL DEFAULT '' CHECK (length(description) <= 500),
    -- env: an environment variable; file: /run/iglu/personal/<name>.
    delivery    text        NOT NULL DEFAULT 'env' CHECK (delivery IN ('env', 'file')),
    -- NULL: all the person's igloos; otherwise only these.
    igloo_ids   uuid[],
    expires_at  timestamptz,
    created_at  timestamptz NOT NULL DEFAULT now(),
    rotated_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (user_id, name)
);

-- +goose Down
DROP TABLE personal_secrets;
