-- +goose Up
-- A published snapshot's files (spec §24.2), each sealed with Iglu's
-- encryption keys and stored once per site by content; versions name them
-- in their manifest.
CREATE TABLE site_blobs (
    site_id uuid   NOT NULL REFERENCES sites (id) ON DELETE CASCADE,
    sha256  bytea  NOT NULL CHECK (length(sha256) = 32),
    size    bigint NOT NULL CHECK (size >= 0),
    sealed  bytea  NOT NULL,
    PRIMARY KEY (site_id, sha256)
);

-- +goose Down
DROP TABLE site_blobs;
