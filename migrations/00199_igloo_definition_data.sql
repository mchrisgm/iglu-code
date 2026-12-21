-- +goose Up
-- Numbered 00199, past 00108 which made the table (D-170).
-- The data sources a saved igloo definition attaches when it is provisioned
-- (spec §13.4: igloo configurations carry their data attachments), each
-- {"source": slug, "mode": read|read_write}.
ALTER TABLE igloo_definitions ADD COLUMN data_json jsonb NOT NULL DEFAULT '[]';

-- +goose Down
ALTER TABLE igloo_definitions DROP COLUMN data_json;
