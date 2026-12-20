-- +goose Up
-- The secrets catalogue (spec §12.10): which Key Vault secrets Iglu may hand
-- to igloos, and under which environment variable. Iglu stores the vault
-- secret's name, never its value.
CREATE TABLE secrets_catalog (
    -- The name policies and dialogs use, such as market-data-key.
    id                   text        PRIMARY KEY CHECK (id ~ '^[a-z0-9][a-z0-9-]{0,62}[a-z0-9]$'),
    name                 text        NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    description          text        NOT NULL DEFAULT '' CHECK (length(description) <= 2000),
    -- Key Vault secret names are 1 to 127 letters, digits and dashes.
    keyvault_secret_name text        NOT NULL CHECK (keyvault_secret_name ~ '^[0-9A-Za-z-]{1,127}$'),
    env_var_name         text        NOT NULL CHECK (env_var_name ~ '^[A-Z][A-Z0-9_]{1,63}$'),
    owner_user_id        uuid        REFERENCES users (id) ON DELETE SET NULL,
    -- The data sources' scale (§8.1).
    classification       text        NOT NULL DEFAULT 'confidential'
                                     CHECK (classification IN ('public', 'internal', 'confidential', 'restricted')),
    version              integer     NOT NULL DEFAULT 1,
    created_at           timestamptz NOT NULL DEFAULT now(),
    updated_at           timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX secrets_catalog_name ON secrets_catalog (lower(name));
-- Two secrets under one variable would overwrite each other in an igloo.
CREATE UNIQUE INDEX secrets_catalog_env_var ON secrets_catalog (env_var_name);

-- +goose Down
DROP TABLE secrets_catalog;
