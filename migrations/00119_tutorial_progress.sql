-- +goose Up
-- Each person's place in each tutorial (spec §29.3). Tutorials themselves
-- are YAML (built in, or custom ones stored later); progress names them by
-- id and version. score is the last quiz score (quizzes can be retried);
-- passed_version and passed_at stay from the last pass, so a failed retry
-- never takes away a passed tutorial.
CREATE TABLE tutorial_progress (
    user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    tutorial_id text NOT NULL CHECK (tutorial_id ~ '^[a-z0-9]+(-[a-z0-9]+)*$' AND length(tutorial_id) <= 60),
    version integer NOT NULL CHECK (version >= 1),
    status text NOT NULL DEFAULT 'in_progress' CHECK (status IN ('in_progress', 'completed')),
    step integer NOT NULL DEFAULT 0 CHECK (step BETWEEN 0 AND 49),
    answers jsonb NOT NULL DEFAULT '{}',
    score integer CHECK (score BETWEEN 0 AND 100),
    passed_version integer CHECK (passed_version >= 1),
    passed_at timestamptz,
    started_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    completed_at timestamptz,
    PRIMARY KEY (user_id, tutorial_id)
);

-- +goose Down
DROP TABLE tutorial_progress;
