-- +goose Up
-- Publishing a snapshot from an igloo whose downloads need approval (spec
-- §24.2) is a download request that names a site: approving it puts the files
-- online instead of giving a link. The site is not a foreign key, as the igloo
-- is not: the request outlives both.
ALTER TABLE download_requests
    ADD COLUMN site_id    uuid,
    ADD COLUMN site_name  text NOT NULL DEFAULT '',
    ADD COLUMN file_count int  NOT NULL GENERATED ALWAYS AS (jsonb_array_length(files)) STORED;
CREATE INDEX download_requests_site ON download_requests (site_id) WHERE site_id IS NOT NULL;

-- The requests with their first 20 files, for lists: a site may hold 5,000.
-- The same columns in the same order as the table.
CREATE VIEW download_requests_brief AS
SELECT id, igloo_id, igloo_name, requester_id, justification, status, jsonb_path_query_array(files, '$[0 to 19]') AS files, total_bytes,
       checks, rules, group_ids, approvals_needed, auto_approved, created_at, expires_at, decided_at, link_expires_at, uses_left, staged,
       site_id, site_name, file_count
FROM download_requests;

-- +goose Down
DROP VIEW download_requests_brief;
ALTER TABLE download_requests DROP COLUMN site_id, DROP COLUMN site_name, DROP COLUMN file_count;
