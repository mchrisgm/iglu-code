-- +goose Up
-- A private site may also be open to its project's collaborators (spec §24.3).
ALTER TABLE sites ADD COLUMN include_collaborators boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE sites DROP COLUMN include_collaborators;
