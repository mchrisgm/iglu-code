-- +goose Up
-- Naming rules (spec §10.1): how new repository, project, igloo and site
-- names are made and checked. Policies name rules in projects.naming_rules.
CREATE TABLE naming_rules (
    -- The id policies name, such as quant-repos.
    id              text        PRIMARY KEY CHECK (id ~ '^[a-z0-9][a-z0-9-]{0,62}[a-z0-9]$'),
    name            text        NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    applies_to      text        NOT NULL CHECK (applies_to IN ('repo', 'project', 'igloo', 'site')),
    template        text        NOT NULL CHECK (length(template) BETWEEN 1 AND 200),
    allowed_pattern text        NOT NULL DEFAULT '^[a-z0-9][a-z0-9-]{1,62}[a-z0-9]$' CHECK (length(allowed_pattern) <= 200),
    min_len         integer     NOT NULL DEFAULT 3 CHECK (min_len >= 1),
    max_len         integer     NOT NULL DEFAULT 64 CHECK (max_len >= min_len AND max_len <= 100),
    "case"          text        NOT NULL DEFAULT 'lower' CHECK ("case" IN ('lower', 'any')),
    separator       text        NOT NULL DEFAULT '-' CHECK (separator IN ('-', '_', '.', '')),
    reserved_words  text[]      NOT NULL DEFAULT '{}',
    uniqueness      text        NOT NULL DEFAULT 'provider_org' CHECK (uniqueness IN ('provider_org', 'global')),
    user_editable   text        NOT NULL DEFAULT 'locked' CHECK (user_editable IN ('locked', 'editable_within_rules')),
    description     text        NOT NULL DEFAULT '' CHECK (length(description) <= 500),
    version         integer     NOT NULL DEFAULT 1,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX naming_rules_name ON naming_rules (lower(name));

-- +goose Down
DROP TABLE naming_rules;
