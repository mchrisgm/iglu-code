-- +goose Up
-- Secret-scanning findings already written to the audit log (spec §12.12),
-- by the id the igloo's hook gave each one, so a finding the agent reports
-- again is not audited twice. The findings themselves live in the audit
-- log; rows older than 30 days are dropped (the agent reports 8 days).
CREATE TABLE secret_scan_events (
    igloo_id uuid        NOT NULL,
    event_id text        NOT NULL CHECK (length(event_id) BETWEEN 1 AND 100),
    seen_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (igloo_id, event_id)
);
CREATE INDEX secret_scan_events_seen ON secret_scan_events (seen_at);

-- +goose Down
DROP TABLE secret_scan_events;
