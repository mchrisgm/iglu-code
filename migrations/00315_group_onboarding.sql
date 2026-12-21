-- +goose Up
-- First-day onboarding driven by groups (spec §4.2, §29.1): a default
-- persona, a welcome message, tutorials pinned for members, and whether the
-- guided tour is mandatory. People keep the persona they start with.
ALTER TABLE groups
    ADD COLUMN default_persona      text   CHECK (default_persona IN ('developer', 'analyst', 'other')),
    ADD COLUMN welcome_message      text   NOT NULL DEFAULT '' CHECK (length(welcome_message) <= 1000),
    ADD COLUMN onboarding_tutorials text[] NOT NULL DEFAULT '{}' CHECK (cardinality(onboarding_tutorials) <= 20),
    ADD COLUMN tour_mandatory       boolean NOT NULL DEFAULT false;
ALTER TABLE users ADD COLUMN persona text CHECK (persona IN ('developer', 'analyst', 'other'));

-- +goose Down
ALTER TABLE users DROP COLUMN persona;
ALTER TABLE groups DROP COLUMN tour_mandatory, DROP COLUMN onboarding_tutorials, DROP COLUMN welcome_message, DROP COLUMN default_persona;
