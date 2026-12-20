-- +goose Up
-- The catalogue secrets last handed to each igloo (spec §12.10), by id, so
-- the reconcile loop can tell when a policy or catalogue change means an
-- igloo holds a secret it may no longer have. Names only, never values.
ALTER TABLE igloos ADD COLUMN delivered_secrets text[] NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE igloos DROP COLUMN delivered_secrets;
