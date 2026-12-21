-- +goose Up
-- Every credential the data broker handed an igloo (spec §8.6): the rate
-- limit counts them, and Who has access and the data access report show the
-- last one. Never the value.
CREATE TABLE data_credential_issues (
    id        bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    igloo_id  uuid        NOT NULL REFERENCES igloos (id) ON DELETE CASCADE,
    source_id uuid        NOT NULL REFERENCES data_sources (id) ON DELETE CASCADE,
    user_id   uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    auth_mode text        NOT NULL,
    purpose   text        NOT NULL,
    issued_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX data_credential_issues_igloo ON data_credential_issues (igloo_id, issued_at);
CREATE INDEX data_credential_issues_source ON data_credential_issues (source_id, user_id, issued_at);

-- +goose Down
DROP TABLE data_credential_issues;
