-- +goose Up
-- What people report with Report a problem (spec §13.5). A draft is what the
-- person looks at before they send it, and there is one for each person.
CREATE TABLE problem_reports (
    id          uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id     uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    igloo_id    uuid        REFERENCES igloos (id) ON DELETE SET NULL,
    igloo_name  text        NOT NULL DEFAULT '',
    -- The diagnostics as text, just as the person saw them and the ticket has
    -- them. Empty once they are past their retention.
    diagnostics text        NOT NULL CHECK (length(diagnostics) <= 300000),
    description text        NOT NULL DEFAULT '' CHECK (length(description) <= 4000),
    status      text        NOT NULL DEFAULT 'draft' CHECK (status IN ('draft', 'open', 'closed')),
    created_at  timestamptz NOT NULL DEFAULT now(),
    sent_at     timestamptz,
    closed_at   timestamptz,
    closed_by   uuid        REFERENCES users (id) ON DELETE SET NULL,
    closed_note text        NOT NULL DEFAULT '' CHECK (length(closed_note) <= 1000)
);
CREATE UNIQUE INDEX problem_reports_draft ON problem_reports (user_id) WHERE status = 'draft';
CREATE INDEX problem_reports_user ON problem_reports (user_id, sent_at DESC);
CREATE INDEX problem_reports_status ON problem_reports (status, sent_at DESC);
CREATE INDEX problem_reports_igloo ON problem_reports (igloo_id) WHERE igloo_id IS NOT NULL;
CREATE INDEX problem_reports_closed_by ON problem_reports (closed_by) WHERE closed_by IS NOT NULL;

-- +goose Down
DROP TABLE problem_reports;
