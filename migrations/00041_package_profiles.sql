-- +goose Up
-- Registry profiles (spec §9.2): which registries each package manager uses,
-- in order, plus its options. Policies grant them through
-- packages.package_profiles and igloos name the ones they use.
CREATE TABLE package_profiles (
    id                text        PRIMARY KEY CHECK (id ~ '^[a-z0-9][a-z0-9-]{0,62}[a-z0-9]$'),
    name              text        NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    description       text        NOT NULL DEFAULT '' CHECK (length(description) <= 500),
    -- {"pip": ["nexus-pypi", "extra-pypi"], ...}: registry ids per ecosystem, primary first.
    entries_json      jsonb       NOT NULL DEFAULT '{}',
    -- {"pip": {"timeout": 30}, "npm": {"scopes": {"@firm": "nexus-npm"}}, ...}
    extra_config_json jsonb       NOT NULL DEFAULT '{}',
    version           integer     NOT NULL DEFAULT 1,
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX package_profiles_name ON package_profiles (lower(name));

-- +goose Down
DROP TABLE package_profiles;
