-- +goose Up
-- Merging two users (spec §4): everything the merged-away user had moves to
-- the one kept, and the merged-away row stays, suspended, pointing at it.
-- It is not deleted, because deleting it would also delete its data key and
-- so crypto-shred its name in the audit log (§21.1).
ALTER TABLE users DROP CONSTRAINT users_suspended_reason_check;
ALTER TABLE users ADD CONSTRAINT users_suspended_reason_check CHECK (suspended_reason IN ('provider', 'manual', 'merged'));
ALTER TABLE users
    ADD COLUMN merged_into uuid REFERENCES users (id) ON DELETE SET NULL,
    -- NULL again if the user kept is deleted later.
    ADD CONSTRAINT users_merged_into CHECK (merged_into IS NULL OR suspended_reason = 'merged'),
    ADD CONSTRAINT users_merged_not_self CHECK (merged_into <> id);

-- +goose Down
ALTER TABLE users DROP CONSTRAINT users_merged_not_self, DROP CONSTRAINT users_merged_into, DROP COLUMN merged_into;
UPDATE users SET suspended_reason = 'manual' WHERE suspended_reason = 'merged';
ALTER TABLE users DROP CONSTRAINT users_suspended_reason_check;
ALTER TABLE users ADD CONSTRAINT users_suspended_reason_check CHECK (suspended_reason IN ('provider', 'manual'));
