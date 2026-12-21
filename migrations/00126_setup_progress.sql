-- +goose Up
-- The admin first-run setup wizard (spec §29.3): one row for the install.
-- steps holds what a person recorded for each step (done for the steps Iglu
-- cannot check itself, skipped, and the web zone's last DNS and TLS test);
-- the rest of a step's state is read from Iglu itself each time.
CREATE TABLE setup_progress (
    id boolean PRIMARY KEY DEFAULT true CHECK (id),
    steps jsonb NOT NULL DEFAULT '{}',
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE setup_progress;
