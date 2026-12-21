-- +goose Up
-- Draining a node and recovering a failed one (spec §15.3): igloos move off it one by one, shown as
-- 'moving'; running ones wait until drain_at, 10 minutes after their owners
-- were told, unless the drain is urgent.
ALTER TABLE igloos DROP CONSTRAINT igloos_status_check;
ALTER TABLE igloos ADD CONSTRAINT igloos_status_check CHECK (status IN (
    'waiting', 'queued', 'creating', 'starting', 'configuring', 'cloning', 'running',
    'stopping', 'stopped', 'saving', 'saved', 'restoring', 'moving', 'archived',
    'quarantined', 'error', 'deleting'));
ALTER TABLE capacity_nodes ADD COLUMN drain_at timestamptz,
    ADD COLUMN drain_note text NOT NULL DEFAULT '' CHECK (length(drain_note) <= 500),
    -- Recovering a failed node's igloos (spec §15.3): set when an admin
    -- confirms it is powered off; the drain worker recovers them one by one.
    ADD COLUMN recover_at timestamptz;

-- +goose Down
ALTER TABLE capacity_nodes DROP COLUMN drain_at, DROP COLUMN drain_note, DROP COLUMN recover_at;
UPDATE igloos SET status = 'error', error = 'Interrupted while moving to another node' WHERE status = 'moving';
ALTER TABLE igloos DROP CONSTRAINT igloos_status_check;
ALTER TABLE igloos ADD CONSTRAINT igloos_status_check CHECK (status IN (
    'waiting', 'queued', 'creating', 'starting', 'configuring', 'cloning', 'running',
    'stopping', 'stopped', 'saving', 'saved', 'restoring', 'archived',
    'quarantined', 'error', 'deleting'));
