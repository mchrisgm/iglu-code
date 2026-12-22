-- +goose Up
-- The jobs an imported igloo had (spec §13.4), made again, switched off, when
-- its owner provisions the definition.
ALTER TABLE igloo_definitions ADD COLUMN jobs_json jsonb NOT NULL DEFAULT '[]';

-- +goose Down
ALTER TABLE igloo_definitions DROP COLUMN jobs_json;
