-- +goose Up
-- The policy versions that shaped an igloo's entitlements at its last
-- reconcile (spec §13.2): [{"id", "name", "version"}], sorted by name.
ALTER TABLE igloos ADD COLUMN policy_versions_json jsonb NOT NULL DEFAULT '[]'
    CHECK (jsonb_typeof(policy_versions_json) = 'array');

-- +goose Down
ALTER TABLE igloos DROP COLUMN policy_versions_json;
