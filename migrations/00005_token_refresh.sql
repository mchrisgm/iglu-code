-- +goose Up
-- When each account's provider was last asked about it (spec §4, the
-- 15-minute refresh), and why a user is suspended: 'provider' when a sign-in
-- provider stopped vouching for them, which a fresh verified sign-in lifts,
-- or 'manual' when a person suspended them, which only a person lifts.
ALTER TABLE identities ADD COLUMN token_checked_at timestamptz;
ALTER TABLE users ADD COLUMN suspended_reason text CHECK (suspended_reason IN ('provider', 'manual'));
UPDATE users SET suspended_reason = 'manual' WHERE status = 'suspended';
ALTER TABLE users ADD CONSTRAINT users_suspended_reason CHECK ((status = 'suspended') = (suspended_reason IS NOT NULL));

-- +goose Down
ALTER TABLE users DROP CONSTRAINT users_suspended_reason;
ALTER TABLE users DROP COLUMN suspended_reason;
ALTER TABLE identities DROP COLUMN token_checked_at;
