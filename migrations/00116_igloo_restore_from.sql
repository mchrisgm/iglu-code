-- +goose Up
-- The backup a new igloo is restored from instead of cloned from its
-- template (spec §15.3, "Restore as new igloo"); NULL for a cloned igloo.
ALTER TABLE igloos ADD COLUMN restore_from text
    CHECK (restore_from IS NULL OR length(restore_from) BETWEEN 1 AND 300);

-- +goose Down
ALTER TABLE igloos DROP COLUMN restore_from;
