-- +goose Up
-- AI assistants that connect to Iglu's own MCP address (extension spec §51).
-- They sign in like the iglu command does, so their tokens are kept with its
-- own: a row is of the command, of an assistant that its person connected in
-- the browser (app), or a key that they made by hand.
ALTER TABLE cli_tokens
    ADD COLUMN kind text NOT NULL DEFAULT 'command' CHECK (kind IN ('command', 'app', 'key')),
    -- The assistant's registration, which alone may use the refresh token.
    ADD COLUMN client_hash bytea,
    -- How the person was signed in when they allowed it, and when they had last
    -- entered their credentials. The admin rights of an assistant go by these.
    ADD COLUMN auth_provider text NOT NULL DEFAULT '',
    ADD COLUMN authenticated_at timestamptz,
    ALTER COLUMN refresh_hash DROP NOT NULL;
ALTER TABLE cli_tokens ADD CONSTRAINT cli_tokens_refresh_check CHECK ((kind = 'key') = (refresh_hash IS NULL));

-- Authorization codes: what the browser takes back to the assistant once its
-- person agreed. One lives a minute and works once.
CREATE TABLE assistant_codes (
    code_hash bytea PRIMARY KEY,
    user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    scopes text[] NOT NULL,
    client_hash bytea NOT NULL,
    name text NOT NULL,
    redirect_uri text NOT NULL,
    -- The PKCE challenge (RFC 7636), always S256.
    challenge text NOT NULL,
    auth_provider text NOT NULL,
    authenticated_at timestamptz,
    expires_at timestamptz NOT NULL
);
CREATE INDEX assistant_codes_expires_at ON assistant_codes (expires_at);

-- +goose Down
DROP TABLE assistant_codes;
DELETE FROM cli_tokens WHERE kind <> 'command';
ALTER TABLE cli_tokens DROP CONSTRAINT cli_tokens_refresh_check;
ALTER TABLE cli_tokens
    DROP COLUMN kind,
    DROP COLUMN client_hash,
    DROP COLUMN auth_provider,
    DROP COLUMN authenticated_at,
    ALTER COLUMN refresh_hash SET NOT NULL;
