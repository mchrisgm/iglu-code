-- +goose Up
-- HTTPS at home with a certificate authority of Iglu's own (extension spec
-- §48): its certificate, its key sealed with the platform keyring, the hosts
-- that it was made for, and whether Iglu refuses plain HTTP.
ALTER TABLE installation
    ADD COLUMN https_ca_pem  text    NOT NULL DEFAULT '',
    ADD COLUMN https_key_enc bytea   NOT NULL DEFAULT '',
    ADD COLUMN https_hosts   text[]  NOT NULL DEFAULT '{}',
    ADD COLUMN https_only    boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE installation
    DROP COLUMN https_only,
    DROP COLUMN https_hosts,
    DROP COLUMN https_key_enc,
    DROP COLUMN https_ca_pem;
