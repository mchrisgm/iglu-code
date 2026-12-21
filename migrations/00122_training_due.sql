-- +goose Up
-- When a required tutorial someone passed is due again (spec §29.3): after a
-- new version of the tutorial or once learning.recert_days have passed.
-- The date is set the first time Iglu sees the pass lapse, so it does not
-- move from one look to the next, and removed when they pass again.
CREATE TABLE training_due (
    user_id     uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    tutorial_id text        NOT NULL CHECK (tutorial_id ~ '^[a-z0-9]+(-[a-z0-9]+)*$' AND length(tutorial_id) <= 60),
    due_at      timestamptz NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, tutorial_id)
);

-- +goose Down
DROP TABLE training_due;
