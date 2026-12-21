-- +goose Up
-- Emergency stops (spec §15.1): one row per stop, one item per igloo in its
-- scope, so progress (done, failed, remaining) can be shown live.
CREATE TABLE ops_stops (
    id          uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    scope       text        NOT NULL CHECK (scope IN ('all', 'groups', 'templates', 'users', 'tag')),
    -- Group, template or user ids, or the one Proxmox tag; empty for all.
    targets     text[]      NOT NULL DEFAULT '{}',
    mode        text        NOT NULL CHECK (mode IN ('save_and_stop', 'hard_stop', 'network_cut')),
    reason      text        NOT NULL,
    created_by  uuid        REFERENCES users (id) ON DELETE SET NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    finished_at timestamptz,
    CHECK ((scope = 'all') = (cardinality(targets) = 0))
);

CREATE TABLE ops_stop_items (
    stop_id     uuid        NOT NULL REFERENCES ops_stops (id) ON DELETE CASCADE,
    igloo_id    uuid        NOT NULL REFERENCES igloos (id) ON DELETE CASCADE,
    status      text        NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'done', 'failed', 'skipped')),
    error       text        NOT NULL DEFAULT '',
    finished_at timestamptz,
    PRIMARY KEY (stop_id, igloo_id)
);

-- A stop made for users or a tag leaves a freeze on the owners it reached.
ALTER TABLE ops_freezes DROP CONSTRAINT ops_freezes_scope_check;
ALTER TABLE ops_freezes ADD CONSTRAINT ops_freezes_scope_check CHECK (scope IN ('all', 'groups', 'templates', 'users'));

-- Set while an igloo's network is cut (a network_cut stop, later quarantine):
-- the reconciler keeps the cut firewall in place of the baseline.
ALTER TABLE igloos ADD COLUMN network_cut_at timestamptz;

-- +goose Down
ALTER TABLE igloos DROP COLUMN network_cut_at;
DELETE FROM ops_freezes WHERE scope = 'users';
ALTER TABLE ops_freezes DROP CONSTRAINT ops_freezes_scope_check;
ALTER TABLE ops_freezes ADD CONSTRAINT ops_freezes_scope_check CHECK (scope IN ('all', 'groups', 'templates'));
DROP TABLE ops_stop_items;
DROP TABLE ops_stops;
