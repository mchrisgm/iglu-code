-- +goose Up
-- Whether a suspended site was paused by its owner, and so comes back paused.
ALTER TABLE sites ADD COLUMN was_paused boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE sites DROP COLUMN was_paused;
