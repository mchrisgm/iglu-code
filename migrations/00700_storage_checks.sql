-- +goose Up
-- Whether each storage and folder is encrypted at rest, as the last check on
-- its host found (spec §18): scripts/check-storage-encryption.sh, run by
-- iglu-hostd or by hand and given to iglu-admin storage import-check.
CREATE TABLE storage_checks (
    -- The host that ran the check, by its own short name.
    node        text        NOT NULL CHECK (length(node) BETWEEN 1 AND 63),
    kind        text        NOT NULL CHECK (kind IN ('storage', 'path')),
    -- The Proxmox storage, or the folder's path on that host.
    name        text        NOT NULL CHECK (length(name) BETWEEN 1 AND 1000),
    type        text        NOT NULL DEFAULT '' CHECK (length(type) <= 100),
    -- What Iglu wrote into the folder, if it is one of Iglu's.
    marker      text        NOT NULL DEFAULT '' CHECK (length(marker) <= 32),
    encrypted   boolean     NOT NULL,
    cipher      text        NOT NULL DEFAULT '' CHECK (length(cipher) <= 100),
    keys_loaded boolean     NOT NULL,
    detail      text        NOT NULL DEFAULT '' CHECK (length(detail) <= 1000),
    source      text        NOT NULL CHECK (source IN ('node', 'import')),
    checked_at  timestamptz NOT NULL,
    PRIMARY KEY (node, kind, name)
);

-- +goose Down
DROP TABLE storage_checks;
