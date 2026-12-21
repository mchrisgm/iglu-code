-- +goose Up
-- The hash of the data files each igloo's agent last took (spec §8.6). In
-- the database because any Iglu instance may run the next reconcile pass.
ALTER TABLE igloos ADD COLUMN data_files_hash text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE igloos DROP COLUMN data_files_hash;
