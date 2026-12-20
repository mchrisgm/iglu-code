-- +goose Up
-- CA bundles (spec §9.1): the certificates of the firm's private CAs, so
-- igloos trust internal registries. Certificates are public; a bundle never
-- holds a key.
CREATE TABLE ca_bundles (
    -- The name registries point at, such as firm-root.
    id         text        PRIMARY KEY CHECK (id ~ '^[a-z0-9][a-z0-9-]{0,62}[a-z0-9]$'),
    name       text        NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    pem        text        NOT NULL CHECK (octet_length(pem) BETWEEN 1 AND 65536),
    notes      text        NOT NULL DEFAULT '' CHECK (length(notes) <= 2000),
    version    integer     NOT NULL DEFAULT 1,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX ca_bundles_name ON ca_bundles (lower(name));

-- A bundle a registry points at cannot be deleted.
ALTER TABLE package_registries ADD COLUMN ca_bundle_name text REFERENCES ca_bundles (id);

-- +goose Down
ALTER TABLE package_registries DROP COLUMN ca_bundle_name;
DROP TABLE ca_bundles;
