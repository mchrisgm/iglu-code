-- +goose Up
-- Backups of an Iglu at home (extension spec §49.2): the owner's passphrase,
-- sealed with the platform keyring, the folder that gets one every day, when
-- the last daily one was made, and why the last try failed.
ALTER TABLE installation
    ADD COLUMN backup_passphrase_enc bytea       NOT NULL DEFAULT '',
    ADD COLUMN backup_folder         text        NOT NULL DEFAULT '',
    ADD COLUMN backup_at             timestamptz,
    ADD COLUMN backup_problem        text        NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE installation
    DROP COLUMN backup_problem,
    DROP COLUMN backup_at,
    DROP COLUMN backup_folder,
    DROP COLUMN backup_passphrase_enc;
