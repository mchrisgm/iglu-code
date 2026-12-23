-- +goose Up
-- The repository Iglu's configuration goes to (spec §13.4, configuration as
-- code). One row, locked by the server that reads or writes the repository.
CREATE TABLE config_git (
    one          boolean     PRIMARY KEY DEFAULT true CHECK (one),
    -- What the rest of the row is about: other settings start it afresh.
    repo         text        NOT NULL DEFAULT '',
    branch       text        NOT NULL DEFAULT '',
    -- The last commit Iglu made there.
    commit_sha   text        NOT NULL DEFAULT '',
    committed_at timestamptz,
    -- The SHA-256 of each file when the repository and Iglu last agreed on it,
    -- by path: what tells a change in Iglu from an edit in the repository.
    agreed_json  jsonb       NOT NULL DEFAULT '{}',
    -- The files edited in the repository since: [{"path", "change"}].
    drift_json   jsonb       NOT NULL DEFAULT '[]',
    problem      text        NOT NULL DEFAULT '',
    checked_at   timestamptz
);
INSERT INTO config_git DEFAULT VALUES;

-- The commit that carried an applied change, empty until one has.
ALTER TABLE change_requests ADD COLUMN git_commit text NOT NULL DEFAULT '';
CREATE INDEX change_requests_for_git ON change_requests (applied_at) WHERE status = 'applied' AND git_commit = '';

-- +goose Down
DROP INDEX change_requests_for_git;
ALTER TABLE change_requests DROP COLUMN git_commit;
DROP TABLE config_git;
