-- +goose Up
-- Sign-ins of the iglu command (spec §24.7): the OAuth 2.0 device flow (RFC
-- 8628) and the tokens it ends in. Only hashes of secrets are stored.
CREATE TABLE device_codes (
    device_hash bytea PRIMARY KEY,
    -- What the person types or checks on /device. It is not a secret: alone it
    -- gives nothing, and it lives ten minutes.
    user_code text NOT NULL UNIQUE,
    scopes text[] NOT NULL,
    machine text NOT NULL,
    os text NOT NULL,
    client_version text NOT NULL,
    ip inet,
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    poll_seconds integer NOT NULL DEFAULT 5,
    last_polled_at timestamptz,
    -- Who decided and what, once someone has.
    user_id uuid REFERENCES users (id) ON DELETE CASCADE,
    approved boolean,
    CHECK ((user_id IS NULL) = (approved IS NULL))
);
CREATE INDEX device_codes_expires_at ON device_codes (expires_at);

CREATE TABLE cli_tokens (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    scopes text[] NOT NULL,
    token_hash bytea NOT NULL UNIQUE,
    token_expires_at timestamptz NOT NULL,
    refresh_hash bytea NOT NULL UNIQUE,
    -- The refresh token before this one. Seeing it again means that two
    -- machines hold the same sign-in, so it ends.
    spent_refresh_hash bytea UNIQUE,
    machine text NOT NULL,
    os text NOT NULL,
    client_version text NOT NULL,
    ip inet,
    created_at timestamptz NOT NULL,
    last_used_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    revoked_at timestamptz
);
CREATE INDEX cli_tokens_user_id ON cli_tokens (user_id);

-- Whoever suspends a person, and however, their CLI tokens end with it (spec
-- §24.7) and stay ended if the person comes back.
-- +goose StatementBegin
CREATE FUNCTION revoke_cli_tokens() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE cli_tokens SET revoked_at = now() WHERE user_id = NEW.id AND revoked_at IS NULL;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER users_revoke_cli_tokens AFTER UPDATE OF status ON users
    FOR EACH ROW WHEN (NEW.status <> 'active') EXECUTE FUNCTION revoke_cli_tokens();

-- What someone did with the iglu command is audited as such.
ALTER TABLE audit_events DROP CONSTRAINT audit_events_auth_provider_check;
ALTER TABLE audit_events ADD CONSTRAINT audit_events_auth_provider_check CHECK (auth_provider IN ('', 'microsoft', 'github', 'breakglass', 'cli'));

-- +goose Down
ALTER TABLE audit_events DROP CONSTRAINT audit_events_auth_provider_check;
ALTER TABLE audit_events ADD CONSTRAINT audit_events_auth_provider_check CHECK (auth_provider IN ('', 'microsoft', 'github', 'breakglass')) NOT VALID;
DROP TRIGGER users_revoke_cli_tokens ON users;
DROP FUNCTION revoke_cli_tokens();
DROP TABLE cli_tokens;
DROP TABLE device_codes;
