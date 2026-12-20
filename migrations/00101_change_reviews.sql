-- +goose Up
-- Retrospective review (spec §13.1): a change that applied without a second
-- person, as an emergency or in bootstrap mode, is reviewed by one afterwards.
ALTER TABLE change_requests
    ADD COLUMN reviewed_by    uuid        REFERENCES users (id) ON DELETE SET NULL,
    ADD COLUMN reviewed_at    timestamptz,
    ADD COLUMN review_comment text        NOT NULL DEFAULT '' CHECK (length(review_comment) <= 1000);
CREATE INDEX change_requests_unreviewed ON change_requests (applied_at)
    WHERE status = 'applied' AND mode IN ('emergency', 'bootstrap') AND reviewed_at IS NULL;

-- The change request that last set a value or gave a role (D-009).
ALTER TABLE settings ADD CONSTRAINT settings_change_request_fk
    FOREIGN KEY (change_request_id) REFERENCES change_requests (id) ON DELETE SET NULL;
ALTER TABLE setting_ceilings ADD CONSTRAINT setting_ceilings_change_request_fk
    FOREIGN KEY (change_request_id) REFERENCES change_requests (id) ON DELETE SET NULL;
ALTER TABLE role_assignments ADD CONSTRAINT role_assignments_change_request_fk
    FOREIGN KEY (change_request_id) REFERENCES change_requests (id) ON DELETE SET NULL;

-- +goose Down
ALTER TABLE role_assignments DROP CONSTRAINT role_assignments_change_request_fk;
ALTER TABLE setting_ceilings DROP CONSTRAINT setting_ceilings_change_request_fk;
ALTER TABLE settings DROP CONSTRAINT settings_change_request_fk;
DROP INDEX change_requests_unreviewed;
ALTER TABLE change_requests DROP COLUMN review_comment, DROP COLUMN reviewed_at, DROP COLUMN reviewed_by;
