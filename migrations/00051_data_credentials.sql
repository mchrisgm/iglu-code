-- +goose Up
-- People's own credentials for data sources that allow user_password (spec
-- §8.2, Profile → Data credentials). The password is sealed with the keyring,
-- bound to the row, and leaves Iglu only through the data broker. Credentials
-- kept for one session only are never written here.
CREATE TABLE data_credentials (
    user_id    uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    source_id  uuid        NOT NULL REFERENCES data_sources (id) ON DELETE CASCADE,
    username   text        NOT NULL,
    secret_enc bytea       NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, source_id)
);

-- +goose Down
DROP TABLE data_credentials;
