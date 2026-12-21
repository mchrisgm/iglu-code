-- +goose Up
-- Old issuances are purged by time (spec §8.6, kept as long as hourly usage).
CREATE INDEX data_credential_issues_issued ON data_credential_issues (issued_at);

-- +goose Down
DROP INDEX data_credential_issues_issued;
