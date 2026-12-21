-- +goose Up
-- A waiting request's place ahead of the first-in, first-out order (spec
-- §12.9): 1 when its owner is in a priority group, 2 when an admin promoted it.
ALTER TABLE igloos ADD COLUMN wait_priority smallint NOT NULL DEFAULT 0 CHECK (wait_priority BETWEEN 0 AND 2);

-- +goose Down
ALTER TABLE igloos DROP COLUMN wait_priority;
