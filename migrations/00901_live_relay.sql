-- +goose Up
-- The leader's last sample of the live console (spec §19.5), for the consoles
-- open on other servers. It is written only while one of them wants it.
CREATE UNLOGGED TABLE live_relay (
    id         integer     PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    wanted_at  timestamptz NOT NULL DEFAULT now(),
    sampled_at timestamptz,
    snapshot   bytea, -- as JSON; empty when sampling failed
    failure    text        NOT NULL DEFAULT ''
);

-- Recent log lines of every server, for the live console while two or more run:
-- alone, a server shows the lines it has in memory. The leader keeps the
-- newest of each source.
CREATE UNLOGGED TABLE console_lines (
    -- Above every number a server gives its own lines in memory.
    id     bigint GENERATED ALWAYS AS IDENTITY (START WITH 1000000000000) PRIMARY KEY,
    source text   NOT NULL CHECK (source IN ('platform', 'egress', 'data', 'edge')),
    line   text   NOT NULL
);
CREATE INDEX console_lines_source ON console_lines (source, id);

-- +goose Down
DROP TABLE console_lines;
DROP TABLE live_relay;
