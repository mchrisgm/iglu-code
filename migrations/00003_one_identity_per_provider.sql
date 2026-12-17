-- +goose Up
-- A user holds at most one account of each provider (spec §4: "One user can
-- have both identities"). Linking relies on this, so the database enforces it.
CREATE UNIQUE INDEX identities_user_provider ON identities (user_id, provider);

-- +goose Down
DROP INDEX identities_user_provider;
