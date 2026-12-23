-- +goose Up
-- What a new repository's default branch asks for (spec §10.1). A location
-- names one in repo_locations.branch_protection_profile_id.
CREATE TABLE branch_protection_profiles (
    id                    text        PRIMARY KEY CHECK (id ~ '^[a-z0-9][a-z0-9-]{0,62}[a-z0-9]$'),
    name                  text        NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    description           text        NOT NULL DEFAULT '' CHECK (length(description) <= 500),
    require_pull_requests boolean     NOT NULL DEFAULT true,
    -- Approvals a pull request needs; GitHub takes up to 6.
    min_reviewers         integer     NOT NULL DEFAULT 1 CHECK (min_reviewers BETWEEN 0 AND 6),
    block_force_push      boolean     NOT NULL DEFAULT true,
    -- Status checks a pull request must pass, by name.
    required_checks       text[]      NOT NULL DEFAULT '{}',
    version               integer     NOT NULL DEFAULT 1,
    created_at            timestamptz NOT NULL DEFAULT now(),
    updated_at            timestamptz NOT NULL DEFAULT now(),
    CHECK (require_pull_requests OR min_reviewers = 0),
    CHECK (require_pull_requests OR block_force_push OR required_checks <> '{}')
);
CREATE UNIQUE INDEX branch_protection_profiles_name ON branch_protection_profiles (lower(name));

-- The step comes after the first commit, which a protected branch would
-- refuse. It keeps its own problem, so it does not hide another step's.
ALTER TABLE project_setups
    ADD COLUMN protection_profile_id text        NOT NULL DEFAULT '',
    ADD COLUMN protect_step          text        NOT NULL DEFAULT 'skipped' CHECK (protect_step IN ('done', 'failed', 'pending', 'skipped')),
    ADD COLUMN protect_problem       text        NOT NULL DEFAULT '',
    ADD COLUMN protect_checked_at    timestamptz;
CREATE INDEX project_setups_protection ON project_setups (protect_checked_at) WHERE protect_step = 'pending';

-- +goose Down
ALTER TABLE project_setups
    DROP COLUMN protection_profile_id, DROP COLUMN protect_step, DROP COLUMN protect_problem, DROP COLUMN protect_checked_at;
DROP TABLE branch_protection_profiles;
