-- +goose Up
-- When the person last entered their credentials at the provider, which can
-- be long before the session began when single sign-on let them in. Step-up
-- (spec §4) asks whether it is recent. NULL: the provider did not say.
ALTER TABLE sessions ADD COLUMN authenticated_at timestamptz;

-- +goose Down
ALTER TABLE sessions DROP COLUMN authenticated_at;
