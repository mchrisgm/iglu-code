-- +goose Up
-- Contextual nudges (spec §29.3): whether the person switched them off on
-- Profile, and the features whose "New to this?" chip they dismissed.
ALTER TABLE onboarding_progress
    ADD COLUMN nudges_off       boolean NOT NULL DEFAULT false,
    ADD COLUMN nudges_dismissed text[]  NOT NULL DEFAULT '{}' CHECK (cardinality(nudges_dismissed) <= 100);

-- +goose Down
ALTER TABLE onboarding_progress DROP COLUMN nudges_off, DROP COLUMN nudges_dismissed;
