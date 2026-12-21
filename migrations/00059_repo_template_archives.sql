-- +goose Up
-- Uploaded starters (spec §10.1: "Uploads are tarballs ≤ 20 MB, stored
-- encrypted"). An upload template's ref is its archive's SHA-256; the
-- archive is sealed with the platform keyring, the hash as its context.
CREATE TABLE repo_template_archives (
    sha256      text        PRIMARY KEY CHECK (sha256 ~ '^[0-9a-f]{64}$'),
    sealed      bytea       NOT NULL,
    bytes       integer     NOT NULL CHECK (bytes BETWEEN 1 AND 20971520),
    files       integer     NOT NULL,
    uploaded_by uuid        REFERENCES users (id) ON DELETE SET NULL,
    created_at  timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE repo_template_archives;
