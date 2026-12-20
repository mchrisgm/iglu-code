-- +goose Up
-- Configuration bundles uploaded for import (spec §13.4, §27). A validation
-- keeps the bundle and what was found in it; the import that follows names
-- it, adds the admin's choices (mapping_json) and the change request that
-- applies it. Imports never touch audit logs, usage history or igloo disks.
CREATE TABLE config_imports (
    id                uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    bundle            bytea       NOT NULL,
    manifest_json     jsonb       NOT NULL,
    diff_json         jsonb       NOT NULL,
    mapping_json      jsonb       NOT NULL DEFAULT '{}',
    change_request_id uuid        REFERENCES change_requests (id) ON DELETE SET NULL,
    status            text        NOT NULL DEFAULT 'validated'
                      CHECK (status IN ('validated', 'proposed', 'applied', 'rejected', 'failed')),
    created_by        uuid        REFERENCES users (id) ON DELETE SET NULL,
    created_at        timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX config_imports_created_at ON config_imports (created_at DESC);

-- +goose Down
DROP TABLE config_imports;
