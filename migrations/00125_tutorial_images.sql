-- +goose Up
-- Pictures in custom tutorials (spec §29.3: "images (uploaded, max 2 MB
-- each)"). An image is named by the SHA-256 of its bytes, so the same
-- picture is stored once and a configuration bundle can carry it under the
-- same name. Only raster types are kept: an SVG can carry script.
CREATE TABLE tutorial_images (
    id text PRIMARY KEY CHECK (id ~ '^[0-9a-f]{64}$'),
    content_type text NOT NULL CHECK (content_type IN ('image/png', 'image/jpeg', 'image/gif', 'image/webp')),
    data bytea NOT NULL CHECK (octet_length(data) BETWEEN 1 AND 2097152),
    created_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE tutorial_images;
