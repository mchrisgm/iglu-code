-- +goose Up
-- The language versions chosen in the new-igloo dialog (spec §12.22), as
-- {lang: {"version": v, "source": "policy"|"user"}}; the first configure
-- installs them and records each in igloo_runtimes.
ALTER TABLE igloos ADD COLUMN runtimes_json jsonb NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE igloos DROP COLUMN runtimes_json;
