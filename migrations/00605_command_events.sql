-- +goose Up
-- The commands typed in igloos' terminals while command audit is on (spec
-- §12.13), already redacted. Kept for privacy.retention_command_events_days,
-- also after the igloo is gone. Expand only.
CREATE TABLE command_events (
    -- The agent's own, so that a report sent twice is stored once.
    id          uuid        PRIMARY KEY,
    igloo_id    uuid        NOT NULL,
    igloo_name  text        NOT NULL,
    -- The igloo's owner at the time. Erasing the person deletes them (§21.1).
    user_id     uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    -- By the igloo's clock, but never later than received_at.
    at          timestamptz NOT NULL,
    received_at timestamptz NOT NULL,
    tty         text        NOT NULL,
    cwd         text        NOT NULL,
    exit_code   smallint    NOT NULL,
    command     text        NOT NULL
);
CREATE INDEX command_events_user ON command_events (user_id, at DESC, id DESC);
CREATE INDEX command_events_igloo ON command_events (igloo_id, at DESC, id DESC);
CREATE INDEX command_events_received ON command_events (received_at);
CREATE INDEX command_events_igloo_received ON command_events (igloo_id, received_at);

-- +goose Down
DROP TABLE command_events;
