-- +goose Up
-- The sites an imported igloo hosted (spec §13.4), hosted again when its
-- owner provisions the definition.
ALTER TABLE igloo_definitions ADD COLUMN sites_json jsonb NOT NULL DEFAULT '[]';

-- +goose Down
ALTER TABLE igloo_definitions DROP COLUMN sites_json;
