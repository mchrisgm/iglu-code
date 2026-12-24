-- GitHub access tokens shared by every server (spec §4, D-948).

-- +goose Up
-- GitHub ends an account's access token when any server trades the refresh
-- token, so the servers share the newest one. It is sealed as the refresh
-- token is. Expand only: an older server keeps its own copy in memory.
ALTER TABLE identities ADD COLUMN access_token bytea;
ALTER TABLE identities ADD COLUMN access_expires_at timestamptz;

-- +goose Down
ALTER TABLE identities DROP COLUMN access_expires_at;
ALTER TABLE identities DROP COLUMN access_token;
