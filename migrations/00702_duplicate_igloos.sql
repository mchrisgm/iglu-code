-- +goose Up
-- Duplicating an igloo (spec §25.1). Where the policy asks for approval, leave
-- to do it once goes through the approvers of downloads: a request that names
-- no files.
ALTER TABLE download_requests
    ADD COLUMN kind text NOT NULL DEFAULT 'files' CHECK (kind IN ('files', 'duplicate'));

DROP VIEW download_requests_brief;
CREATE VIEW download_requests_brief AS
SELECT id, igloo_id, igloo_name, requester_id, justification, status, jsonb_path_query_array(files, '$[0 to 19]') AS files, total_bytes,
       checks, rules, group_ids, approvals_needed, auto_approved, created_at, expires_at, decided_at, link_expires_at, uses_left, staged,
       site_id, site_name, file_count, kind
FROM download_requests;

-- What a duplicate's disk is copied from (igloos.Duplicate): the igloo, one of
-- its save points or its disk now, and whether to stop it first. Not a foreign
-- key: when the igloo is gone, building the duplicate fails and says so.
ALTER TABLE igloos ADD COLUMN duplicate_from jsonb;

-- +goose Down
ALTER TABLE igloos DROP COLUMN duplicate_from;
DROP VIEW download_requests_brief;
DELETE FROM download_requests WHERE kind <> 'files';
ALTER TABLE download_requests DROP COLUMN kind;
CREATE VIEW download_requests_brief AS
SELECT id, igloo_id, igloo_name, requester_id, justification, status, jsonb_path_query_array(files, '$[0 to 19]') AS files, total_bytes,
       checks, rules, group_ids, approvals_needed, auto_approved, created_at, expires_at, decided_at, link_expires_at, uses_left, staged,
       site_id, site_name, file_count
FROM download_requests;
