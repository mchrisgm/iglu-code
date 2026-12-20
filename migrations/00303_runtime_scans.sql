-- +goose Up
-- The vulnerability scan taken when a runtime version is imported
-- (spec §12.22): the same summary as a template scan (§12.7). Publishing
-- needs one.
ALTER TABLE runtimes ADD COLUMN scan_json jsonb, ADD COLUMN scanned_at timestamptz;

-- +goose Down
ALTER TABLE runtimes DROP COLUMN scan_json, DROP COLUMN scanned_at;
