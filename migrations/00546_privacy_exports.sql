-- +goose Up
-- Personal data exports waiting in the download staging store (spec §21.1):
-- one link each, for the person who asked, that expires. The audit log is the
-- record of an export; a row goes with its file.
CREATE TABLE privacy_exports (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    subject_id   uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    requested_by uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    file_name    text NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    expires_at   timestamptz NOT NULL
);

-- +goose Down
DROP TABLE privacy_exports;
