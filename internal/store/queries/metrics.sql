-- name: ChangeRequestCounts :many
-- Configuration change requests by status (spec §19.2 iglu_change_requests).
SELECT status, count(*)::int AS requests FROM change_requests GROUP BY status;

-- name: SiteCounts :many
-- Hosted sites that have not ended (spec §19.2 iglu_sites).
SELECT exposure, state, count(*)::int AS sites FROM sites WHERE ended_at IS NULL GROUP BY exposure, state;

-- name: DriveCounts :many
-- Network drives attached to running igloos (spec §19.2 iglu_drive_mounts):
-- mounted, pending (its mount waits for the next start), or why it is not.
SELECT (CASE WHEN a.status = 'attached' AND a.status_reason = '' THEN 'mounted'
             WHEN a.status = 'attached' THEN 'pending' ELSE a.status END)::text AS state, count(*)::int AS drives
FROM data_attachments a JOIN data_sources s ON s.id = a.source_id JOIN igloos i ON i.id = a.igloo_id
WHERE s.type IN ('smb', 'nfs') AND i.status = 'running'
GROUP BY 1;
