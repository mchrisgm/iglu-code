-- +goose Up
-- Saved igloo definitions (spec §13.4): an igloo configuration imported from
-- a bundle or a settings file, kept until its owner provisions it. Nothing is
-- built; provisioning sends it through the ordinary create route, which
-- checks it against the owner's entitlements then.
CREATE TABLE igloo_definitions (
    id             uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    owner_id       uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name           text        NOT NULL CHECK (length(name) BETWEEN 1 AND 64),
    description    text        NOT NULL DEFAULT '' CHECK (length(description) <= 500),
    template_id    text        NOT NULL DEFAULT '' CHECK (length(template_id) <= 63),
    settings_json  jsonb       NOT NULL CHECK (jsonb_typeof(settings_json) = 'object'),
    created_by     uuid        REFERENCES users (id) ON DELETE SET NULL,
    created_at     timestamptz NOT NULL DEFAULT now(),
    UNIQUE (owner_id, name)
);

-- +goose Down
DROP TABLE igloo_definitions;
