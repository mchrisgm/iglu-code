-- +goose Up
-- The break-glass account (spec §4): one local admin, off until the host CLI
-- turns it on for a while with a printed one-time password. Signing in also
-- needs a TOTP code. The TOTP secret is sealed with the keyring; only the
-- SHA-256 of the one-time password is kept, and the last TOTP step used, so a
-- code works once.
CREATE TABLE break_glass (
    only_row        boolean     PRIMARY KEY DEFAULT true CHECK (only_row),
    user_id         uuid        NOT NULL UNIQUE REFERENCES users (id),
    totp_secret_enc bytea       NOT NULL,
    password_hash   bytea,
    enabled_until   timestamptz,
    last_step       bigint      NOT NULL DEFAULT 0
);

ALTER TABLE sessions DROP CONSTRAINT sessions_auth_provider_check;
ALTER TABLE sessions ADD CONSTRAINT sessions_auth_provider_check CHECK (auth_provider IN ('microsoft', 'github', 'breakglass'));
ALTER TABLE audit_events DROP CONSTRAINT audit_events_auth_provider_check;
ALTER TABLE audit_events ADD CONSTRAINT audit_events_auth_provider_check CHECK (auth_provider IN ('', 'microsoft', 'github', 'breakglass'));

-- +goose Down
DELETE FROM sessions WHERE auth_provider = 'breakglass';
ALTER TABLE sessions DROP CONSTRAINT sessions_auth_provider_check;
ALTER TABLE sessions ADD CONSTRAINT sessions_auth_provider_check CHECK (auth_provider IN ('microsoft', 'github'));
ALTER TABLE audit_events DROP CONSTRAINT audit_events_auth_provider_check;
ALTER TABLE audit_events ADD CONSTRAINT audit_events_auth_provider_check CHECK (auth_provider IN ('', 'microsoft', 'github')) NOT VALID;
DROP TABLE break_glass;
