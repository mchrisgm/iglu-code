-- +goose Up
-- A team's hosted sites are a pooled limit too (spec §5.8), so its history
-- records them.
ALTER TABLE group_quota_samples ADD COLUMN sites integer NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE group_quota_samples DROP COLUMN sites;
