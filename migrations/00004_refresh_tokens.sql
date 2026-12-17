-- +goose Up
-- The provider's refresh token for each account, sealed with the keyring
-- (spec §3, §4) and bound to its row, so it only opens where it was stored.
-- NULL until the account signs in with a provider that issues one.
ALTER TABLE identities ADD COLUMN refresh_token bytea;

-- +goose Down
ALTER TABLE identities DROP COLUMN refresh_token;
