-- +goose Up
-- What the repository an igloo was made for declares for it (spec §11.1), as
-- Iglu read and checked it, and how far its setup steps are.
CREATE TABLE igloo_setup (
    igloo_id uuid PRIMARY KEY REFERENCES igloos (id) ON DELETE CASCADE,
    provider text NOT NULL,
    repo text NOT NULL,
    ref text NOT NULL,
    -- The clone's folder, the file in it, and the file's SHA-256: the agent
    -- runs a step only from the same bytes.
    dir text NOT NULL,
    file text NOT NULL,
    sha256 text NOT NULL,
    -- repoconfig.Config
    config_json jsonb NOT NULL,
    -- undone: a reset took the clone and all the steps did.
    state text NOT NULL CHECK (state IN ('pending', 'running', 'done', 'failed', 'undone')),
    -- The step to run next, or that runs now as run_id.
    step int NOT NULL DEFAULT 0,
    run_id uuid UNIQUE,
    sent_at timestamptz,
    heard_at timestamptz,
    -- igloos.SetupResult of every step that ended, in order.
    results_json jsonb NOT NULL DEFAULT '[]',
    updated_at timestamptz NOT NULL
);
CREATE INDEX igloo_setup_open ON igloo_setup (updated_at) WHERE state IN ('pending', 'running');

-- The repository's extensions are installed as the person's are, but stay
-- off the person's own list.
ALTER TABLE igloo_personal ADD COLUMN repo_extensions_due boolean NOT NULL DEFAULT false;

-- Steps' output is kept for 30 days.
CREATE INDEX igloo_events_setup_step ON igloo_events (ts) WHERE kind = 'setup.step_ended';

-- +goose Down
DROP INDEX igloo_events_setup_step;
ALTER TABLE igloo_personal DROP COLUMN repo_extensions_due;
DROP TABLE igloo_setup;
