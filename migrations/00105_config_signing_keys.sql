-- +goose Up
-- Iglu's Ed25519 keys for signing configuration bundles (spec §13.4). The
-- private key is sealed with the server's keyring; one key is in use at a
-- time, and retired keys stay so bundles they signed still verify.
CREATE TABLE config_signing_keys (
    id                 text PRIMARY KEY,
    public_key         bytea NOT NULL CHECK (length(public_key) = 32),
    private_key_sealed bytea NOT NULL,
    created_at         timestamptz NOT NULL DEFAULT now(),
    retired_at         timestamptz
);
CREATE UNIQUE INDEX config_signing_keys_current ON config_signing_keys ((true)) WHERE retired_at IS NULL;

-- +goose Down
DROP TABLE config_signing_keys;
