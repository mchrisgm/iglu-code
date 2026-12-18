-- +goose Up
-- Iglu's internal certificate authority (spec §12.3): it signs the internal
-- listener's certificate, and templates trust it. One row; the private key
-- is sealed with IGLU_ENC_KEYS.
CREATE TABLE internal_ca (
    id         smallint    PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    cert_pem   text        NOT NULL,
    key_sealed bytea       NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE internal_ca;
