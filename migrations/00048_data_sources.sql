-- +goose Up
-- The data source catalogue (spec §8.1): every firm data source, defined once
-- by IT. Credentials are Key Vault secret names, never secrets (§8.2).
CREATE TABLE data_sources (
    id                       uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    slug                     text        NOT NULL UNIQUE CHECK (slug ~ '^[a-z0-9][a-z0-9-]{0,46}[a-z0-9]$'),
    name                     text        NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    description              text        NOT NULL DEFAULT '' CHECK (length(description) <= 2000),
    type                     text        NOT NULL CHECK (type IN ('smb', 'nfs', 'mssql', 'postgres', 'mysql', 'oracle', 'odbc_generic',
                                             'snowflake', 'databricks', 'azure_blob', 'adls', 's3', 'http_api')),
    owner_user_ids           uuid[]      NOT NULL DEFAULT '{}',
    steward_group_id         uuid        REFERENCES groups (id) ON DELETE SET NULL,
    environment              text        NOT NULL CHECK (environment IN ('dev', 'test', 'uat', 'prod')),
    classification           text        NOT NULL CHECK (classification IN ('public', 'internal', 'confidential', 'restricted')),
    config_json              jsonb       NOT NULL DEFAULT '{}',
    auth_modes_allowed       text[]      NOT NULL CHECK (cardinality(auth_modes_allowed) > 0
                                             AND auth_modes_allowed <@ ARRAY['service', 'user_password', 'entra_token', 'anonymous']),
    -- {"read": "<Key Vault name>", "read_write": "<Key Vault name>"}
    secret_refs_json         jsonb       NOT NULL DEFAULT '{}',
    discoverable             boolean     NOT NULL,
    barrier_side             text        NOT NULL DEFAULT '' CHECK (length(barrier_side) <= 100),
    tags                     text[]      NOT NULL DEFAULT '{}',
    docs_url                 text        NOT NULL DEFAULT '' CHECK (length(docs_url) <= 2000),
    review_due_at            timestamptz,
    owner_can_grant_directly boolean     NOT NULL DEFAULT false,
    enabled                  boolean     NOT NULL DEFAULT true,
    version                  integer     NOT NULL DEFAULT 1,
    created_at               timestamptz NOT NULL DEFAULT now(),
    updated_at               timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX data_sources_name ON data_sources (lower(name));
CREATE INDEX data_sources_tags ON data_sources USING gin (tags);

-- +goose Down
DROP TABLE data_sources;
