-- +goose Up
-- A person's data export holds their typed commands only when a command
-- auditor agrees to that export (spec §21.1). One row is one ask, for one
-- export by the officer who asked. Expand only.
CREATE TABLE command_export_requests (
    id           uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    subject_id   uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    requested_by uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    reason       text        NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    decided_by   uuid        REFERENCES users (id) ON DELETE SET NULL,
    decided_at   timestamptz,
    approved     boolean,
    comment      text        NOT NULL DEFAULT '',
    used_at      timestamptz,
    CHECK ((decided_at IS NULL) = (approved IS NULL))
);
CREATE UNIQUE INDEX command_export_requests_open ON command_export_requests (subject_id, requested_by) WHERE decided_at IS NULL;
CREATE INDEX command_export_requests_newest ON command_export_requests (created_at DESC);

-- +goose Down
DROP TABLE command_export_requests;
