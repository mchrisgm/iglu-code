-- +goose Up
-- Freezes (spec §15.1): while one is in force, igloos in its scope cannot be
-- created, started or resumed; running ones carry on. A freeze can be
-- scheduled ahead, and an emergency stop leaves one on until it is lifted.
CREATE TABLE ops_freezes (
    id         uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    scope      text        NOT NULL CHECK (scope IN ('all', 'groups', 'templates')),
    -- Group ids or template ids, by scope; empty for all.
    targets    text[]      NOT NULL DEFAULT '{}',
    message    text        NOT NULL,
    eta        timestamptz,
    starts_at  timestamptz NOT NULL DEFAULT now(),
    reason     text        NOT NULL DEFAULT '',
    -- What made it: an admin, or an emergency stop (the stop's id).
    stop_id    uuid,
    created_by uuid        REFERENCES users (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    lifted_at  timestamptz,
    lifted_by  uuid        REFERENCES users (id) ON DELETE SET NULL,
    CHECK ((scope = 'all') = (cardinality(targets) = 0))
);

CREATE INDEX ops_freezes_open ON ops_freezes (starts_at) WHERE lifted_at IS NULL;

-- +goose Down
DROP TABLE ops_freezes;
