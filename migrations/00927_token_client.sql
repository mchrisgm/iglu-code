-- +goose Up
-- The client ID a refresh token was given to. A provider refuses the token to
-- any other one, with the words it has for a leaver (issue #434). Empty where
-- it is not known: from before this column, or told to wait for a sign-in.
ALTER TABLE identities ADD COLUMN token_client text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE identities DROP COLUMN token_client;
