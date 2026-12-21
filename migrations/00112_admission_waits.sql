-- +goose Up
-- Waiting for admission (spec §5.8, §12.9). A create that does not fit waits
-- as a 'waiting' igloo; a start or resume that does not fit leaves the igloo
-- stopped or saved with the wait recorded. The queue is every igloo with a
-- wait_action, oldest wait_since first.
ALTER TABLE igloos DROP CONSTRAINT igloos_status_check;
ALTER TABLE igloos ADD CONSTRAINT igloos_status_check CHECK (status IN (
    'waiting', 'queued', 'creating', 'starting', 'configuring', 'cloning', 'running',
    'stopping', 'stopped', 'saving', 'saved', 'restoring', 'archived',
    'quarantined', 'error', 'deleting'));
ALTER TABLE igloos
    ADD COLUMN wait_action     text CHECK (wait_action IN ('create', 'start', 'resume')),
    -- The save point a resume restores.
    ADD COLUMN wait_save_point text,
    -- The group whose quota it waits for, and the words shown to its owner.
    ADD COLUMN wait_group_id   uuid REFERENCES groups (id) ON DELETE SET NULL,
    ADD COLUMN wait_reason     text NOT NULL DEFAULT '',
    ADD COLUMN wait_since      timestamptz,
    ADD COLUMN wait_until      timestamptz,
    ADD CONSTRAINT igloos_wait_whole CHECK ((wait_action IS NULL) = (wait_since IS NULL) AND (wait_action IS NULL) = (wait_until IS NULL)),
    ADD CONSTRAINT igloos_waiting_creates CHECK ((status = 'waiting') = (wait_action IS NOT DISTINCT FROM 'create'));
CREATE INDEX igloos_waits ON igloos (wait_since, id) WHERE wait_action IS NOT NULL;

-- +goose Down
DROP INDEX igloos_waits;
DELETE FROM igloos WHERE status = 'waiting';
ALTER TABLE igloos DROP CONSTRAINT igloos_waiting_creates, DROP CONSTRAINT igloos_wait_whole,
    DROP COLUMN wait_action, DROP COLUMN wait_save_point, DROP COLUMN wait_group_id,
    DROP COLUMN wait_reason, DROP COLUMN wait_since, DROP COLUMN wait_until;
ALTER TABLE igloos DROP CONSTRAINT igloos_status_check;
ALTER TABLE igloos ADD CONSTRAINT igloos_status_check CHECK (status IN (
    'queued', 'creating', 'starting', 'configuring', 'cloning', 'running',
    'stopping', 'stopped', 'saving', 'saved', 'restoring', 'archived',
    'quarantined', 'error', 'deleting'));
