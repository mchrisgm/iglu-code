-- +goose Up
-- How a project's new repository was set up (spec §10.1): each step is
-- recorded, so a repository created with a later step failed shows that
-- step and can be retried, and nothing is silently half-done.
CREATE TABLE project_setups (
    project_id     uuid        PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    location_id    text        NOT NULL,
    naming_rule_id text        NOT NULL,
    -- Empty for no starter.
    template_id    text        NOT NULL DEFAULT '',
    provider       text        NOT NULL CHECK (provider IN ('azure_devops', 'github')),
    full_name      text        NOT NULL,
    visibility     text        NOT NULL CHECK (visibility IN ('private', 'internal')),
    default_branch text        NOT NULL,
    -- Each step is done, failed, pending (waits on an igloo) or skipped.
    repo_step      text        NOT NULL CHECK (repo_step IN ('done', 'failed', 'pending', 'skipped')),
    team_step      text        NOT NULL CHECK (team_step IN ('done', 'failed', 'pending', 'skipped')),
    commit_step    text        NOT NULL CHECK (commit_step IN ('done', 'failed', 'pending', 'skipped')),
    -- What went wrong with the last failed step, for the project page.
    problem        text        NOT NULL DEFAULT '',
    updated_at     timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE project_setups;
