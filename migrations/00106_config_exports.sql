-- +goose Up
-- Every configuration bundle made (spec §13.4, §27): what it holds, whose
-- scope it was cut to, its SHA-256 and who made it. path is where a
-- scheduled backup wrote it; empty for a download.
CREATE TABLE config_exports (
    id             uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    selection_json jsonb       NOT NULL,
    scope_json     jsonb       NOT NULL,
    sha256         text        NOT NULL CHECK (sha256 ~ '^[0-9a-f]{64}$'),
    created_by     uuid        REFERENCES users (id) ON DELETE SET NULL,
    created_at     timestamptz NOT NULL DEFAULT now(),
    path           text        NOT NULL DEFAULT ''
);
CREATE INDEX config_exports_created_at ON config_exports (created_at DESC);

-- +goose Down
DROP TABLE config_exports;
