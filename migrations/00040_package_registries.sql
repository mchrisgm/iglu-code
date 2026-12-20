-- +goose Up
-- Package registries (spec §9.1): the package sources IT defines once and
-- registry profiles pick from. Credentials are a Key Vault secret's name,
-- never the secret.
CREATE TABLE package_registries (
    -- The id profiles name the registry by, such as nexus-pypi.
    id                 text        PRIMARY KEY CHECK (id ~ '^[a-z0-9][a-z0-9-]{0,62}[a-z0-9]$'),
    name               text        NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    ecosystem          text        NOT NULL CHECK (ecosystem IN ('pip', 'npm', 'apt', 'conda', 'maven', 'gradle', 'nuget', 'go', 'cargo', 'cran', 'openvsx')),
    url                text        NOT NULL CHECK (length(url) BETWEEN 1 AND 2000),
    auth_type          text        NOT NULL DEFAULT 'none' CHECK (auth_type IN ('none', 'basic', 'bearer', 'netrc')),
    auth_secret_name   text        NOT NULL DEFAULT '',
    trusted_host       boolean     NOT NULL DEFAULT false,
    is_public_upstream boolean     NOT NULL DEFAULT false,
    notes              text        NOT NULL DEFAULT '' CHECK (length(notes) <= 2000),
    enabled            boolean     NOT NULL DEFAULT true,
    version            integer     NOT NULL DEFAULT 1,
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now(),
    CHECK ((auth_type = 'none') = (auth_secret_name = ''))
);
CREATE UNIQUE INDEX package_registries_name ON package_registries (lower(name));

-- +goose Down
DROP TABLE package_registries;
