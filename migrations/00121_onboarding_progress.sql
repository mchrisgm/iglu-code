-- +goose Up
-- Each person's first-run onboarding (spec §29.1): the welcome flow, the
-- getting-started checklist and the last "What's new" they saw. steps holds,
-- by step id, when the step was first seen done, so a step stays ticked after
-- the audit entry that showed it is purged.
CREATE TABLE onboarding_progress (
    user_id                uuid        PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    welcome                text        NOT NULL DEFAULT 'pending' CHECK (welcome IN ('pending', 'done', 'skipped')),
    welcome_at             timestamptz,
    steps                  jsonb       NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(steps) = 'object'),
    checklist_dismissed_at timestamptz,
    whats_new_seen         text        NOT NULL DEFAULT '',
    created_at             timestamptz NOT NULL DEFAULT now(),
    updated_at             timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE onboarding_progress;
