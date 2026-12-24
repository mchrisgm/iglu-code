-- +goose Up
-- An OIDC account is the pair of issuer and sub (extension spec §34.1). The
-- subject of such a row holds both, as "<issuer> <sub>", so that no query can
-- compare half of the pair; an issuer has no space in it. This reads it back.
ALTER TABLE identities ADD COLUMN issuer text NOT NULL
    GENERATED ALWAYS AS (CASE WHEN provider = 'oidc' THEN split_part(subject, ' ', 1) ELSE '' END) STORED;

-- The last test sign-in at the OIDC provider (§34.5), one row at most: the
-- button cannot be switched on until one has passed with the settings in
-- force, which settings_hash stands for.
CREATE TABLE sign_in_tests (
    provider      text        PRIMARY KEY CHECK (provider = 'oidc'),
    settings_hash text        NOT NULL,
    passed        boolean     NOT NULL,
    report_json   jsonb       NOT NULL,
    tested_by     uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    tested_at     timestamptz NOT NULL
);

-- +goose Down
DROP TABLE sign_in_tests;
ALTER TABLE identities DROP COLUMN issuer;
