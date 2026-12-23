-- +goose Up
-- Two or more Iglu servers can share this database (spec §15.3). Each writes
-- here every few seconds that it runs, and what only it knows, for the others
-- to show. One leads: it holds a session's advisory lock, not a row, so
-- leads says only what it told us last. Unlogged: a few seconds after a
-- crash or a failover the servers have written it again.
CREATE UNLOGGED TABLE server_instances (
    id         uuid        PRIMARY KEY, -- new at every start of a server
    host       text        NOT NULL,
    version    text        NOT NULL,
    started_at timestamptz NOT NULL DEFAULT now(),
    seen_at    timestamptz NOT NULL DEFAULT now(),
    leads      boolean     NOT NULL DEFAULT false,
    -- What it alone knows: its workers' health, open workspaces, refusals.
    report_json jsonb      NOT NULL DEFAULT '{}'
);

-- +goose Down
DROP TABLE server_instances;
