-- +goose Up
-- Git credentials the broker gave each igloo in the last hour (spec §10),
-- so every instance counts the same 60 an hour. Rows older than an hour
-- are removed as the igloo asks again.
CREATE TABLE git_credential_issues (
    igloo_id  uuid        NOT NULL REFERENCES igloos (id) ON DELETE CASCADE,
    issued_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX git_credential_issues_igloo ON git_credential_issues (igloo_id, issued_at);

-- +goose Down
DROP TABLE git_credential_issues;
