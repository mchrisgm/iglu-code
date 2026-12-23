-- +goose Up
-- Recovery at another site (spec §15.3, disaster recovery): until an igloo runs
-- there, one of its own backups is its archive. Unlike an archive Iglu made, it
-- stays when the igloo is back, with the others under the container id that the
-- igloo keeps.
ALTER TABLE igloos ADD COLUMN archive_is_backup boolean NOT NULL DEFAULT false;
-- Since when the container id is the igloo's own. Backups are filed under that
-- id, and an older one under it is an igloo's that had the id before. This says
-- what resumed_at (00808) was for, and also covers an igloo that waited for its
-- container after it was made.
ALTER TABLE igloos ADD COLUMN vmid_at timestamptz NOT NULL DEFAULT now();
UPDATE igloos SET vmid_at = greatest(created_at, resumed_at);
ALTER TABLE igloos DROP COLUMN resumed_at;

-- +goose Down
ALTER TABLE igloos ADD COLUMN resumed_at timestamptz;
UPDATE igloos SET resumed_at = vmid_at;
ALTER TABLE igloos DROP COLUMN vmid_at;
ALTER TABLE igloos DROP COLUMN archive_is_backup;
