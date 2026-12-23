-- +goose Up
-- Restore drills (spec §15.3): every week a few igloo backups, picked at
-- random, are restored apart from everything else to see that they work. The
-- leader runs one drill at a time.
CREATE TABLE restore_drills (
    id           uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    at           timestamptz NOT NULL DEFAULT now(),
    scheduled    boolean     NOT NULL,
    requested_by uuid        REFERENCES users (id) ON DELETE SET NULL, -- who asked for one that is not scheduled
    finished_at  timestamptz,
    result       text        NOT NULL DEFAULT '' CHECK (result IN ('', 'passed', 'failed')),
    detail       text        NOT NULL DEFAULT '', -- why it could not test anything
    CHECK ((finished_at IS NULL) = (result = ''))
);
CREATE UNIQUE INDEX restore_drills_one ON restore_drills ((true)) WHERE finished_at IS NULL;
CREATE INDEX restore_drills_at ON restore_drills (at);

-- One backup a drill restores. While it has a container, vmid, node, ip and mac
-- say which: they are cleared once it is deleted, with what reached its agent.
CREATE TABLE restore_drill_samples (
    id               uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    drill_id         uuid        NOT NULL REFERENCES restore_drills (id) ON DELETE CASCADE,
    position         smallint    NOT NULL,
    igloo_id         uuid        REFERENCES igloos (id) ON DELETE SET NULL,
    igloo_name       text        NOT NULL,
    backup           text        NOT NULL, -- the backup's volume id
    backup_at        timestamptz NOT NULL,
    -- How often it was begun: a server that stops cuts a restore short.
    tries            smallint    NOT NULL DEFAULT 1,
    started_at       timestamptz NOT NULL DEFAULT now(),
    finished_at      timestamptz,
    result           text        NOT NULL DEFAULT '' CHECK (result IN ('', 'passed', 'failed')),
    detail           text        NOT NULL DEFAULT '', -- why it failed
    node             text        NOT NULL DEFAULT '',
    vmid             integer,
    ip               inet,
    mac              macaddr,
    booted_at        timestamptz, -- it may enrol from then, for ten minutes
    cert_fingerprint text        NOT NULL DEFAULT '',
    control_sealed   bytea,
    UNIQUE (drill_id, position),
    CHECK ((finished_at IS NULL) = (result = ''))
);

-- A failed drill is a high-severity alert to the admins (spec §15.3, §17.2).
INSERT INTO anomaly_rules (id, name, description, signal, condition_json, window_minutes, threshold, severity, actions, cooldown_minutes, enabled, builtin) VALUES
    ('restore-drill-failed', 'Restore drill failed', 'A backup that a restore drill tried did not come back to life.',
        'restore_drill', '{}', 60, 0, 'high', '{alert}', 60, true, true);

-- +goose Down
DELETE FROM anomaly_rules WHERE id = 'restore-drill-failed';
DROP TABLE restore_drill_samples;
DROP TABLE restore_drills;
