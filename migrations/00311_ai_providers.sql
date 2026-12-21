-- +goose Up
-- The AI provider catalogue (spec §12.11): the AI assistants igloos may
-- reach. Selecting one in an igloo opens its egress domains and allows its
-- editor extensions; every catalogue domain stays blocked for igloos that
-- did not select it, in every network mode (D-453).
CREATE TABLE ai_providers (
    id             text        PRIMARY KEY CHECK (id ~ '^[a-z0-9][a-z0-9-]{0,62}[a-z0-9]$'),
    name           text        NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    description    text        NOT NULL DEFAULT '' CHECK (length(description) <= 500),
    egress_domains text[]      NOT NULL DEFAULT '{}',
    extension_ids  text[]      NOT NULL DEFAULT '{}',
    via_gateway    boolean     NOT NULL DEFAULT false,
    data_terms_url text        NOT NULL DEFAULT '' CHECK (length(data_terms_url) <= 500),
    enabled        boolean     NOT NULL DEFAULT true,
    version        integer     NOT NULL DEFAULT 1,
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX ai_providers_name ON ai_providers (lower(name));

-- +goose Down
DROP TABLE ai_providers;
