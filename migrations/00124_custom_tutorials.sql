-- +goose Up
-- Tutorials written in Iglu (spec §29.3 authoring), beside the built-in
-- library. document is the tutorial in the built-in YAML format, as JSON;
-- revision counts saves, so an editor working from an old copy is told.
-- History is kept as object versions (§13.2).
CREATE TABLE custom_tutorials (
    id text PRIMARY KEY CHECK (id ~ '^[a-z0-9]+(-[a-z0-9]+)*$' AND length(id) <= 60),
    document jsonb NOT NULL,
    revision integer NOT NULL DEFAULT 1 CHECK (revision >= 1),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE custom_tutorials;
