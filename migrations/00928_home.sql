-- +goose Up
-- Iglu for one person on a home server (extension spec §44, §45).

-- The owner's account, who signs in with a passcode.
ALTER TABLE identities DROP CONSTRAINT identities_provider_check;
ALTER TABLE identities ADD CONSTRAINT identities_provider_check CHECK (provider IN ('microsoft', 'github', 'oidc', 'home'));
ALTER TABLE sessions DROP CONSTRAINT sessions_auth_provider_check;
ALTER TABLE sessions ADD CONSTRAINT sessions_auth_provider_check CHECK (auth_provider IN ('microsoft', 'github', 'breakglass', 'oidc', 'home'));
ALTER TABLE audit_events DROP CONSTRAINT audit_events_auth_provider_check;
ALTER TABLE audit_events ADD CONSTRAINT audit_events_auth_provider_check CHECK (auth_provider IN ('', 'microsoft', 'github', 'breakglass', 'cli', 'oidc', 'home'));

-- What the first start in the browser saved. An installation that its
-- environment configures has no row.
CREATE TABLE installation (
    one               boolean     PRIMARY KEY DEFAULT true CHECK (one),
    kind              text        NOT NULL CHECK (kind IN ('home', 'company')),
    -- What a company would put in the environment, by the variables' names: a
    -- JSON object, sealed with the platform keyring.
    values_enc        bytea       NOT NULL,
    set_up_at         timestamptz NOT NULL DEFAULT now(),
    -- The rest is for a home.
    owner_id          uuid        REFERENCES users (id),
    passcode_hash     text,
    passcode_anywhere boolean     NOT NULL DEFAULT false,
    wrong_passcodes   integer     NOT NULL DEFAULT 0,
    wrong_since       timestamptz NOT NULL DEFAULT now(),
    features_off      text[]      NOT NULL DEFAULT '{}',
    CHECK (kind = 'company' OR (owner_id IS NOT NULL AND passcode_hash IS NOT NULL))
);

-- +goose Down
DROP TABLE installation;
ALTER TABLE audit_events DROP CONSTRAINT audit_events_auth_provider_check;
ALTER TABLE audit_events ADD CONSTRAINT audit_events_auth_provider_check CHECK (auth_provider IN ('', 'microsoft', 'github', 'breakglass', 'cli', 'oidc')) NOT VALID;
DELETE FROM sessions WHERE auth_provider = 'home';
ALTER TABLE sessions DROP CONSTRAINT sessions_auth_provider_check;
ALTER TABLE sessions ADD CONSTRAINT sessions_auth_provider_check CHECK (auth_provider IN ('microsoft', 'github', 'breakglass', 'oidc'));
DELETE FROM identities WHERE provider = 'home';
ALTER TABLE identities DROP CONSTRAINT identities_provider_check;
ALTER TABLE identities ADD CONSTRAINT identities_provider_check CHECK (provider IN ('microsoft', 'github', 'oidc'));
