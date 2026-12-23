-- +goose Up
-- The server working an emergency stop, so another carries on within seconds
-- when that one is gone (spec §15.1, §15.3). NULL for a stop begun before
-- this, which waits until nothing has moved on it for a while.
ALTER TABLE ops_stops ADD COLUMN server_id uuid;

-- +goose Down
ALTER TABLE ops_stops DROP COLUMN server_id;
