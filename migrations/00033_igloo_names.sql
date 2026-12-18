-- +goose Up
-- An igloo's name is unique among its owner's igloos (spec §6), so the
-- dialog can suggest a free one and two quick requests cannot both take it.
CREATE UNIQUE INDEX igloos_owner_name ON igloos (owner_id, name);

-- +goose Down
DROP INDEX igloos_owner_name;
