-- +goose Up
-- The data sources attached to each igloo (spec §8.4, §27). An attachment
-- stands on a policy rule needing no approval (rule_ref) or on a grant
-- (grant_id); it is re-validated whenever it is read and by the reconcile
-- loop, which sets status and status_reason.
CREATE TABLE data_attachments (
    igloo_id      uuid        NOT NULL REFERENCES igloos (id) ON DELETE CASCADE,
    source_id     uuid        NOT NULL REFERENCES data_sources (id) ON DELETE CASCADE,
    mode          text        NOT NULL CHECK (mode IN ('read', 'read_write')),
    auth_mode     text        NOT NULL,
    grant_id      uuid        REFERENCES data_access_grants (id) ON DELETE SET NULL,
    rule_ref      jsonb,
    status        text        NOT NULL DEFAULT 'attached' CHECK (status IN ('attached', 'blocked', 'outside_hours', 'expired', 'error')),
    status_reason text        NOT NULL DEFAULT '',
    attached_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (igloo_id, source_id)
);
CREATE INDEX data_attachments_source ON data_attachments (source_id);

-- +goose Down
DROP TABLE data_attachments;
