-- +goose Up
-- Iglu's own log lines for the live console's Platform source (spec §19.5):
-- copied from the in-memory ring every few seconds and kept for 7 days.
CREATE TABLE platform_logs (
    id    bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    ts    timestamptz NOT NULL,
    level text        NOT NULL,
    event text        NOT NULL DEFAULT '',
    msg   text        NOT NULL DEFAULT '',
    line  jsonb       NOT NULL
);
CREATE INDEX platform_logs_ts ON platform_logs (ts DESC);

-- +goose Down
DROP TABLE platform_logs;
