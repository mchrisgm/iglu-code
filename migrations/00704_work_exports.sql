-- +goose Up
-- Exporting the work folder (spec §25.3) is a download request of its own
-- kind. Making the archive takes minutes, so it starts as preparing. Until it
-- is made, expires_at is when Iglu gives it up unless the server that makes it
-- says it goes on. Expand only.
ALTER TABLE download_requests DROP CONSTRAINT download_requests_kind_check;
ALTER TABLE download_requests ADD CONSTRAINT download_requests_kind_check CHECK (kind IN ('files', 'duplicate', 'work'));
ALTER TABLE download_requests DROP CONSTRAINT download_requests_status_check;
ALTER TABLE download_requests ADD CONSTRAINT download_requests_status_check
    CHECK (status IN ('preparing', 'pending', 'approved', 'rejected', 'expired', 'failed'));

-- +goose Down
DELETE FROM download_requests WHERE kind = 'work';
ALTER TABLE download_requests DROP CONSTRAINT download_requests_kind_check;
ALTER TABLE download_requests ADD CONSTRAINT download_requests_kind_check CHECK (kind IN ('files', 'duplicate'));
ALTER TABLE download_requests DROP CONSTRAINT download_requests_status_check;
ALTER TABLE download_requests ADD CONSTRAINT download_requests_status_check CHECK (status IN ('pending', 'approved', 'rejected', 'expired'));
