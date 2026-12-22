-- +goose Up
-- A cooldown no longer points at its site: deleting an igloo deletes its site
-- rows, and the cascade took the held names with them (spec §24.6).
UPDATE site_names SET site_id = NULL WHERE kind = 'cooldown';

-- +goose Down
-- Nothing to restore: a cooldown never reads its site.
SELECT 1;
