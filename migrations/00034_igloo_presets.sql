-- +goose Up
-- Personal presets for the new-igloo dialog (spec §6): up to five per person,
-- by name. Settings are kept as chosen and checked again when used, since
-- entitlements may change in between.
CREATE TABLE igloo_presets (
    id          uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id     uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name        text        NOT NULL CHECK (length(name) BETWEEN 1 AND 60),
    template_id text        NOT NULL DEFAULT '' CHECK (length(template_id) <= 63),
    settings    jsonb       NOT NULL CHECK (jsonb_typeof(settings) = 'object'),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (user_id, name)
);

-- +goose Down
DROP TABLE igloo_presets;
