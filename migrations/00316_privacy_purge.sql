-- +goose Up
-- One row per night the privacy purge job ran (spec §21.1). Claiming the day's
-- row is how one instance of several runs it, and the report is what Admin →
-- Privacy shows; the audit log holds the same report.
CREATE TABLE privacy_purge_runs (
    day         date        PRIMARY KEY,
    started_at  timestamptz NOT NULL,
    finished_at timestamptz,
    report_json jsonb       NOT NULL DEFAULT '{}'
);

-- Erasure requests (spec §21.1). No foreign key: the person's account is
-- deleted when the erasure finishes, and the row is its record.
CREATE TABLE privacy_erasures (
    user_id      uuid        PRIMARY KEY,
    requested_by uuid,
    requested_at timestamptz NOT NULL DEFAULT now(),
    finished_at  timestamptz,
    certificate  jsonb
);

-- +goose Down
DROP TABLE privacy_erasures;
DROP TABLE privacy_purge_runs;
