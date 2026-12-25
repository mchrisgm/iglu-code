-- +goose Up
-- A version's build for Windows igloos, beside the one for Linux igloos (spec
-- §12.18, §12.22). It is published by itself, so a build that is added to a
-- published version waits for an approval of its own.
ALTER TABLE runtimes
    ADD COLUMN windows_sha256       text        NOT NULL DEFAULT '' CHECK (windows_sha256 = '' OR windows_sha256 ~ '^[0-9a-f]{64}$'),
    ADD COLUMN windows_signature_ok boolean     NOT NULL DEFAULT false,
    ADD COLUMN windows_scan_json    jsonb,
    ADD COLUMN windows_scanned_at   timestamptz,
    ADD COLUMN windows_published_at timestamptz;

-- +goose Down
ALTER TABLE runtimes
    DROP COLUMN windows_sha256,
    DROP COLUMN windows_signature_ok,
    DROP COLUMN windows_scan_json,
    DROP COLUMN windows_scanned_at,
    DROP COLUMN windows_published_at;
