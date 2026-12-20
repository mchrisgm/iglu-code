-- +goose Up
-- "Move to new template" (spec §12.7): the igloo whose work folder a new
-- igloo copies when it is first configured. Cleared if the copy fails; gone
-- with the old igloo when that is deleted.
ALTER TABLE igloos ADD COLUMN moved_from uuid REFERENCES igloos (id) ON DELETE SET NULL;

-- +goose Down
ALTER TABLE igloos DROP COLUMN moved_from;
