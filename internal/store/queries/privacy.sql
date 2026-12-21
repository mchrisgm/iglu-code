-- name: ClaimPurgeRun :execrows
-- Privacy and records (spec §21.1). Every purge below takes one batch of
-- expired rows and skips anything tied to an igloo on legal hold, or to a
-- person who owns one.
INSERT INTO privacy_purge_runs (day, started_at) VALUES (@day, @now) ON CONFLICT DO NOTHING;

-- name: FinishPurgeRun :exec
UPDATE privacy_purge_runs SET finished_at = @now, report_json = @report_json WHERE day = @day;

-- name: LatestPurgeRuns :many
SELECT * FROM privacy_purge_runs ORDER BY day DESC LIMIT @max_rows;

-- name: PurgePlatformLogs :execrows
DELETE FROM platform_logs WHERE id IN (
    SELECT p.id FROM platform_logs p WHERE p.ts < @before ORDER BY p.id LIMIT @max_rows);

-- name: PurgeNotifications :execrows
DELETE FROM notifications WHERE id IN (
    SELECT n.id FROM notifications n
    WHERE n.created_at < @before
      AND NOT EXISTS (SELECT 1 FROM igloos h WHERE h.legal_hold AND h.owner_id = n.user_id)
    LIMIT @max_rows);

-- name: PurgeEgressUsage :execrows
DELETE FROM egress_usage WHERE (igloo_id, host, minute) IN (
    SELECT e.igloo_id, e.host, e.minute FROM egress_usage e
    WHERE e.minute < @before
      AND NOT EXISTS (SELECT 1 FROM igloos h WHERE h.legal_hold AND (h.id = e.igloo_id OR h.owner_id = e.user_id))
    LIMIT @max_rows);

-- name: PurgeDataUsage :execrows
DELETE FROM data_usage WHERE (igloo_id, source_id, hour) IN (
    SELECT d.igloo_id, d.source_id, d.hour FROM data_usage d
    WHERE d.hour < @before
      AND NOT EXISTS (SELECT 1 FROM igloos h WHERE h.legal_hold AND (h.id = d.igloo_id OR h.owner_id = d.user_id))
    LIMIT @max_rows);

-- name: PurgeDataIssues :execrows
DELETE FROM data_credential_issues WHERE id IN (
    SELECT c.id FROM data_credential_issues c
    WHERE c.issued_at < @before
      AND NOT EXISTS (SELECT 1 FROM igloos h WHERE h.legal_hold AND (h.id = c.igloo_id OR h.owner_id = c.user_id))
    LIMIT @max_rows);

-- name: PurgeSiteHours :execrows
DELETE FROM site_request_hours WHERE (site_id, hour) IN (
    SELECT r.site_id, r.hour FROM site_request_hours r
    JOIN sites s ON s.id = r.site_id JOIN igloos i ON i.id = s.igloo_id
    WHERE r.hour < @before AND NOT i.legal_hold
      AND NOT EXISTS (SELECT 1 FROM igloos h WHERE h.legal_hold AND h.owner_id = s.owner_id)
    LIMIT @max_rows);

-- name: PurgeSiteViewers :execrows
DELETE FROM site_viewers WHERE (site_id, user_id) IN (
    SELECT v.site_id, v.user_id FROM site_viewers v
    JOIN sites s ON s.id = v.site_id JOIN igloos i ON i.id = s.igloo_id
    WHERE v.last_seen < @before AND NOT i.legal_hold
      AND NOT EXISTS (SELECT 1 FROM igloos h WHERE h.legal_hold AND h.owner_id IN (s.owner_id, v.user_id))
    LIMIT @max_rows);

-- name: ExpiredPeople :many
-- People whose account has passed its retention: a viewer (no igloos, groups
-- or roles of their own) whose last sign-in, site visit and creation are all
-- before @inactive_before, or a person suspended before @suspended_before
-- whose igloos are gone. Never a break-glass account, a group owner, or
-- anyone with an igloo on legal hold.
SELECT u.id, (u.status = 'suspended')::bool AS suspended FROM users u
WHERE NOT EXISTS (SELECT 1 FROM igloos i WHERE i.owner_id = u.id)
  AND NOT EXISTS (SELECT 1 FROM break_glass b WHERE b.user_id = u.id)
  AND NOT EXISTS (SELECT 1 FROM group_owners o WHERE o.user_id = u.id)
  AND (
    (u.status = 'suspended' AND u.suspended_at < @suspended_before)
    OR (u.status = 'active'
        AND NOT EXISTS (SELECT 1 FROM group_members m WHERE m.user_id = u.id)
        AND NOT EXISTS (SELECT 1 FROM role_assignments a WHERE a.principal_type = 'user' AND a.principal_id = u.id::text)
        AND greatest(u.created_at, u.last_login_at, (SELECT max(v.last_seen) FROM site_viewers v WHERE v.user_id = u.id)) < @inactive_before)
  )
ORDER BY u.id LIMIT @max_rows;

-- name: DeletePersonRoleAssignments :exec
DELETE FROM role_assignments WHERE principal_type = 'user' AND principal_id = @user_id::text;

-- name: DeletePerson :execrows
-- Deleting the user cascades to their identities, sessions, memberships,
-- notifications and data key; the audit rows keep the id and show a former
-- user.
DELETE FROM users WHERE id = @user_id;
