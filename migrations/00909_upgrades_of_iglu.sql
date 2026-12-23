-- Upgrades of Iglu itself (spec §15.4): what `iglu-admin upgrade check` of a
-- release found, and each server's upgrades, so that one can go back.
-- `iglu-admin upgrade` of the next release reads and writes both tables before
-- its own migrations have run, so keep their columns as they are.

-- +goose Up
CREATE TABLE upgrade_checks (
    version     text        PRIMARY KEY,
    report_json jsonb       NOT NULL,
    checked_at  timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE upgrades (
    id              bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    host            text        NOT NULL,
    from_version    text        NOT NULL,
    version         text        NOT NULL,
    -- preparing and called_off changed nothing on the host. One that stays
    -- running was cut off, and one that failed could not go back.
    state           text        NOT NULL DEFAULT 'preparing' CHECK (state IN ('preparing', 'called_off', 'running', 'done', 'failed', 'rolled_back')),
    detail          text        NOT NULL DEFAULT '',
    -- When it asked the server that leads for a configuration bundle.
    bundle_asked_at timestamptz,
    started_at      timestamptz NOT NULL DEFAULT now(),
    ended_at        timestamptz
);

-- +goose Down
DROP TABLE upgrades;
DROP TABLE upgrade_checks;
