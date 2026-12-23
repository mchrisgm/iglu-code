-- +goose Up
-- Recovery at another site (spec §15.3, disaster recovery): until an igloo runs
-- there, one of its own backups is its archive. Unlike an archive Iglu made, it
-- stays when the igloo is back, with the others under the container id that the
-- igloo keeps.
ALTER TABLE igloos ADD COLUMN archive_is_backup boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE igloos DROP COLUMN archive_is_backup;
