-- +goose Up
-- The DLP pattern library (spec §16.1, §5.7 category 14): named regular
-- expressions that download approval scans text with when a policy sets
-- dlp_scan to secrets_and_patterns and names them in dlp_patterns (D-500).
CREATE TABLE dlp_patterns (
    id          text        PRIMARY KEY CHECK (id ~ '^[a-z0-9][a-z0-9-]{0,62}[a-z0-9]$'),
    name        text        NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    description text        NOT NULL DEFAULT '' CHECK (length(description) <= 500),
    regex       text        NOT NULL CHECK (length(regex) BETWEEN 1 AND 2000),
    version     integer     NOT NULL DEFAULT 1,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX dlp_patterns_name ON dlp_patterns (lower(name));

-- The spec's examples that hold at any firm; client ids are each firm's own.
INSERT INTO dlp_patterns (id, name, description, regex) VALUES
    ('isin', 'ISIN', 'International securities identification numbers, such as US0378331005.', '\b[A-Z]{2}[A-Z0-9]{9}[0-9]\b'),
    ('card-number', 'Card-like numbers', 'Runs of 13 to 19 digits, which may be split by spaces or dashes.', '\b(?:[0-9][ -]?){12,18}[0-9]\b');

-- +goose Down
DROP TABLE dlp_patterns;
