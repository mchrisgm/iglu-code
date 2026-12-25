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

-- name: PurgeDownloadRequests :execrows
-- Download request metadata past its retention whose files are gone, unless
-- the igloo or its owner's igloos are on legal hold.
DELETE FROM download_requests WHERE id IN (
    SELECT d.id FROM download_requests d
    WHERE d.created_at < @before AND NOT d.staged
      AND NOT EXISTS (SELECT 1 FROM igloos h WHERE h.legal_hold AND (h.id = d.igloo_id OR h.owner_id = d.requester_id))
    LIMIT @max_rows);

-- name: PurgeTicketLinks :execrows
-- Closed tickets past their retention, unless the requester's igloos are on
-- legal hold, and those of requests that are gone.
DELETE FROM ticket_links WHERE id IN (
    SELECT l.id FROM ticket_links l LEFT JOIN ticket_requests r ON r.kind = l.object_type AND r.id = l.object_id
    WHERE l.done_at IS NOT NULL AND (r.id IS NULL OR l.created_at < @before
      AND NOT EXISTS (SELECT 1 FROM igloos h WHERE h.legal_hold AND h.owner_id = r.requester_id))
    LIMIT @max_rows);

-- name: StagedDownloadsOf :many
-- A person's download requests whose files are still staged, to delete
-- before the person is.
SELECT id FROM download_requests WHERE requester_id = @user_id AND staged;

-- name: PurgeReminders :execrows
DELETE FROM notification_reminders WHERE key IN (
    SELECT r.key FROM notification_reminders r WHERE r.sent_at < @before LIMIT @max_rows);

-- name: RollUpEgressUsage :one
-- Turns old per-minute egress counts into hourly ones and says how many rows
-- went. Only hosts of the given names and wildcard suffixes (AI services)
-- keep their name.
WITH gone AS (
    DELETE FROM egress_usage WHERE (igloo_id, host, minute) IN (
        SELECT e.igloo_id, e.host, e.minute FROM egress_usage e
        WHERE e.minute < date_trunc('hour', @before::timestamptz)
          AND NOT EXISTS (SELECT 1 FROM igloos h WHERE h.legal_hold AND (h.id = e.igloo_id OR h.owner_id = e.user_id))
        LIMIT @max_rows)
    RETURNING *
), kept AS (
    INSERT INTO egress_usage_hours AS u (igloo_id, user_id, host, hour, connections, bytes_up, bytes_down)
    SELECT g.igloo_id, g.user_id,
           CASE WHEN g.host = ANY(@hosts::text[]) OR EXISTS (SELECT 1 FROM unnest(@suffixes::text[]) AS s WHERE right(g.host, length(s)) = s) THEN g.host ELSE '' END AS kept_host,
           date_trunc('hour', g.minute) AS at, sum(g.connections), sum(g.bytes_up), sum(g.bytes_down)
    FROM gone g GROUP BY g.igloo_id, g.user_id, kept_host, at
    ON CONFLICT (igloo_id, user_id, host, hour) DO UPDATE SET connections = u.connections + excluded.connections,
        bytes_up = u.bytes_up + excluded.bytes_up, bytes_down = u.bytes_down + excluded.bytes_down
)
SELECT count(*) FROM gone;

-- name: PurgeEgressUsageHours :execrows
DELETE FROM egress_usage_hours WHERE (igloo_id, user_id, host, hour) IN (
    SELECT e.igloo_id, e.user_id, e.host, e.hour FROM egress_usage_hours e
    WHERE e.hour < @before
      AND NOT EXISTS (SELECT 1 FROM igloos h WHERE h.legal_hold AND (h.id = e.igloo_id OR h.owner_id = e.user_id))
    LIMIT @max_rows);

-- name: PurgeEgressDecisions :execrows
DELETE FROM egress_decisions WHERE (igloo_id, host, port, reason, minute) IN (
    SELECT e.igloo_id, e.host, e.port, e.reason, e.minute FROM egress_decisions e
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
-- whose igloos are gone. Never a break-glass account, a group or project owner, or
-- anyone with an igloo on legal hold or an open alert about them. An account
-- merged into another goes when that one does: it names a person who is still here.
SELECT u.id, (u.status = 'suspended')::bool AS suspended FROM users u
WHERE u.merged_into IS NULL
  AND NOT EXISTS (SELECT 1 FROM igloos i WHERE i.owner_id = u.id)
  AND NOT EXISTS (SELECT 1 FROM break_glass b WHERE b.user_id = u.id)
  AND NOT EXISTS (SELECT 1 FROM group_owners o WHERE o.user_id = u.id)
  AND NOT EXISTS (SELECT 1 FROM projects p WHERE p.owner_id = u.id)
  AND NOT EXISTS (SELECT 1 FROM alerts a WHERE a.user_id = u.id AND a.status IN ('open', 'acknowledged'))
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

-- name: DeletePersonDirectoryRecord :exec
-- What the provider sent about a person over SCIM. @in_use also deletes a
-- record of somebody the provider still has, which it would then send again.
DELETE FROM scim_people p USING identities i JOIN users u ON u.id = i.user_id
WHERE (u.id = @user_id OR u.merged_into = @user_id) AND i.provider = 'oidc' AND i.subject = p.subject
  AND (@in_use::bool OR NOT p.active OR p.deleted_at IS NOT NULL);

-- name: DeletePersonInvitations :exec
-- The invitation a person signed in with names them, and deleting them would
-- only empty its claimed_user_id.
DELETE FROM pending_users WHERE claimed_user_id = @user_id;

-- name: DeletePerson :execrows
-- Deleting the user cascades to their identities, sessions, memberships,
-- notifications and data key; the audit rows keep the id and show a former
-- user. The accounts merged into theirs are the same person.
DELETE FROM users WHERE id = @user_id OR merged_into = @user_id;

-- name: PersonalData :one
-- Everything Iglu's tables hold about one person, for a subject access
-- export (spec §21.1), as one JSON object of sections. Audit events are
-- added in Go, where their personal fields are opened.
SELECT (json_build_object(
  'profile', (SELECT json_build_object('id', u.id, 'display_name', u.display_name, 'email', u.email, 'status', u.status,
      'suspended_at', u.suspended_at, 'created_at', u.created_at, 'last_login_at', u.last_login_at, 'department', u.department,
      'job_title', u.job_title, 'cost_centre', u.cost_centre, 'manager', m.display_name, 'persona', u.persona)
      FROM users u LEFT JOIN users m ON m.id = u.manager_user_id WHERE u.id = @user_id),
  'identities', (SELECT coalesce(json_agg(json_build_object('provider', i.provider, 'login', i.login, 'status', i.status, 'linked_at', i.linked_at) ORDER BY i.linked_at), '[]')
      FROM identities i WHERE i.user_id = @user_id),
  'directory_records', (SELECT coalesce(json_agg(json_build_object('external_id', p.external_id, 'user_name', p.user_name, 'display_name', p.display_name, 'given_name', p.given_name, 'family_name', p.family_name,
      'email', p.email, 'job_title', p.job_title, 'user_type', p.user_type, 'department', p.department, 'cost_centre', p.cost_centre, 'manager', p.manager, 'active', p.active, 'created_at', p.created_at, 'changed_at', p.changed_at,
      'deleted_at', p.deleted_at, 'groups', (SELECT json_agg(g.display_name ORDER BY g.display_name) FROM scim_group_members m JOIN scim_groups g ON g.id = m.group_id WHERE m.person_id = p.id)) ORDER BY p.created_at), '[]')
      FROM scim_people p JOIN identities i ON i.provider = 'oidc' AND i.subject = p.subject WHERE i.user_id = @user_id),
  'groups', (SELECT coalesce(json_agg(json_build_object('group', g.name, 'added_at', gm.added_at, 'expires_at', gm.expires_at) ORDER BY g.name), '[]')
      FROM group_members gm JOIN groups g ON g.id = gm.group_id WHERE gm.user_id = @user_id),
  'groups_owned', (SELECT coalesce(json_agg(g.name ORDER BY g.name), '[]')
      FROM group_owners o JOIN groups g ON g.id = o.group_id WHERE o.user_id = @user_id),
  'projects', (SELECT coalesce(json_agg(json_build_object('project', p.name, 'owner', p.owner_id = @user_id, 'created_at', p.created_at, 'archived_at', p.archived_at) ORDER BY p.name), '[]')
      FROM projects p WHERE p.owner_id = @user_id OR EXISTS (SELECT 1 FROM project_members pm WHERE pm.project_id = p.id AND pm.user_id = @user_id)),
  'tutorials', (SELECT coalesce(json_agg(json_build_object('tutorial', t.tutorial_id, 'version', t.version, 'status', t.status, 'score', t.score, 'passed_version', t.passed_version, 'passed_at', t.passed_at, 'started_at', t.started_at, 'completed_at', t.completed_at) ORDER BY t.tutorial_id), '[]')
      FROM tutorial_progress t WHERE t.user_id = @user_id),
  'training_due', (SELECT coalesce(json_agg(json_build_object('tutorial', d.tutorial_id, 'due_at', d.due_at) ORDER BY d.due_at), '[]')
      FROM training_due d WHERE d.user_id = @user_id),
  'onboarding', (SELECT to_json(o) FROM (SELECT welcome, welcome_at, steps, checklist_dismissed_at, whats_new_seen, nudges_off, nudges_dismissed, created_at FROM onboarding_progress WHERE user_id = @user_id) o),
  'search', (SELECT json_build_object(
      'pinned', (SELECT coalesce(json_agg(json_build_object('type', p.object_type, 'id', p.object_id) ORDER BY p.object_type, p.object_id), '[]') FROM search_pins p WHERE p.user_id = @user_id),
      'recent', (SELECT coalesce(json_agg(json_build_object('type', r.object_type, 'id', r.object_id, 'used_at', r.used_at) ORDER BY r.used_at DESC), '[]') FROM search_recent r WHERE r.user_id = @user_id))),
  'downloads', (SELECT coalesce(json_agg(json_build_object('igloo', d.igloo_name, 'site', d.site_name, 'justification', d.justification, 'status', d.status, 'files', d.files, 'created_at', d.created_at, 'decided_at', d.decided_at) ORDER BY d.created_at), '[]')
      FROM download_requests d WHERE d.requester_id = @user_id),
  'download_decisions', (SELECT coalesce(json_agg(json_build_object('igloo', d.igloo_name, 'approve', x.approve, 'comment', x.comment, 'decided_at', x.decided_at) ORDER BY x.decided_at), '[]')
      FROM download_decisions x JOIN download_requests d ON d.id = x.request_id WHERE x.approver_id = @user_id),
  'roles', (SELECT coalesce(json_agg(json_build_object('role', r.name, 'scope', a.scope_json, 'eligible', a.eligible, 'expires_at', a.expires_at, 'created_at', a.created_at) ORDER BY r.name), '[]')
      FROM role_assignments a JOIN roles r ON r.id = a.role_id WHERE a.principal_type = 'user' AND a.principal_id = cast(@user_id::uuid AS text)),
  'sessions', (SELECT coalesce(json_agg(json_build_object('provider', s.auth_provider, 'ip', s.ip, 'user_agent', s.user_agent, 'created_at', s.created_at, 'last_seen_at', s.last_seen_at, 'expires_at', s.expires_at) ORDER BY s.created_at), '[]')
      FROM sessions s WHERE s.user_id = @user_id),
  'cli_sign_ins', (SELECT coalesce(json_agg(json_build_object('kind', c.kind, 'machine', c.machine, 'os', c.os, 'client_version', c.client_version, 'ip', c.ip, 'scopes', c.scopes, 'created_at', c.created_at, 'last_used_at', c.last_used_at, 'expires_at', c.expires_at) ORDER BY c.created_at), '[]')
      FROM cli_tokens c WHERE c.user_id = @user_id),
  'ssh_keys', (SELECT coalesce(json_agg(json_build_object('label', k.label, 'public_key', k.public_key, 'fingerprint', k.fingerprint, 'created_at', k.created_at, 'expires_at', k.expires_at, 'last_used_at', k.last_used_at) ORDER BY k.created_at), '[]')
      FROM ssh_keys k WHERE k.user_id = @user_id),
  'tunnels', (SELECT coalesce(json_agg(json_build_object('kind', t.kind, 'igloo_id', t.igloo_id, 'port', t.port, 'site_id', t.site_id, 'opened_at', t.opened_at, 'closed_at', t.closed_at, 'bytes_in', t.bytes_in, 'bytes_out', t.bytes_out) ORDER BY t.opened_at), '[]')
      FROM tunnels t WHERE t.user_id = @user_id),
  'editor_settings', (SELECT coalesce(json_agg(json_build_object('saved_at', v.updated_at, 'igloo', i.name, 'extensions', v.extensions_json) ORDER BY v.updated_at), '[]')
      FROM user_settings_sync v LEFT JOIN igloos i ON i.id = v.source_igloo_id WHERE v.user_id = @user_id),
  'dotfiles', (SELECT to_json(d) FROM (SELECT provider, repo, script, updated_at FROM user_dotfiles WHERE user_id = @user_id) d),
  'igloos', (SELECT coalesce(json_agg(json_build_object('name', i.name, 'status', i.status, 'legal_hold', i.legal_hold, 'created_at', i.created_at, 'last_active_at', i.last_active_at) ORDER BY i.created_at), '[]')
      FROM igloos i WHERE i.owner_id = @user_id),
  'transfer_offers', (SELECT coalesce(json_agg(json_build_object('igloo', i.name, 'message', o.message, 'status', o.status, 'created_at', o.created_at, 'decided_at', o.decided_at, 'offered_by_them', o.offered_by = @user_id, 'offered_to_them', o.to_user_id = @user_id) ORDER BY o.created_at), '[]')
      FROM transfer_offers o JOIN igloos i ON i.id = o.igloo_id WHERE @user_id IN (o.from_user_id, o.to_user_id, o.offered_by)),
  'team_templates', (SELECT coalesce(json_agg(json_build_object('name', t.name, 'version', t.version, 'description', t.description, 'note', t.version_note, 'group', g.name, 'published_at', t.built_at, 'deleted_at', t.deleted_at) ORDER BY t.built_at), '[]')
      FROM templates t LEFT JOIN groups g ON g.id = t.owner_group_id WHERE t.author_id = @user_id),
  'template_requests', (SELECT coalesce(json_agg(json_build_object('name', p.name, 'igloo', p.igloo_name, 'note', p.version_note, 'status', p.status, 'created_at', p.created_at) ORDER BY p.created_at), '[]')
      FROM template_publishes p WHERE p.requested_by = @user_id),
  'template_decisions', (SELECT coalesce(json_agg(json_build_object('name', p.name, 'group', g.name, 'decision', d.decision, 'reason', d.reason, 'decided_at', d.decided_at) ORDER BY d.decided_at), '[]')
      FROM template_publish_groups d JOIN template_publishes p ON p.id = d.publish_id JOIN groups g ON g.id = d.group_id WHERE d.decided_by = @user_id),
  'igloo_exports', (SELECT coalesce(json_agg(json_build_object('igloo', e.igloo_name, 'reason', e.reason, 'status', e.status, 'bytes', e.bytes, 'created_at', e.created_at, 'exported_by_them', e.exported_by IS NOT DISTINCT FROM @user_id) ORDER BY e.created_at), '[]')
      FROM igloo_exports e WHERE @user_id IN (e.owner_id, e.exported_by)),
  'jobs', (SELECT coalesce(json_agg(json_build_object('igloo', i.name, 'name', j.name, 'type', j.type, 'command', j.argv_json, 'notebook', j.notebook_path, 'parameters', j.params_json, 'variables', j.env_json, 'schedule', nullif(j.schedule_cron, ''), 'created_at', j.created_at) ORDER BY j.created_at), '[]')
      FROM jobs j JOIN igloos i ON i.id = j.igloo_id WHERE j.owner_id = @user_id),
  'job_runs', (SELECT coalesce(json_agg(json_build_object('job', j.name, 'trigger', r.trigger, 'status', r.status, 'reason', r.reason, 'queued_at', r.queued_at, 'started_at', r.started_at, 'ended_at', r.ended_at, 'exit_code', r.exit_code, 'files', r.output_files_json) ORDER BY r.queued_at), '[]')
      FROM job_runs r JOIN jobs j ON j.id = r.job_id WHERE r.owner_id = @user_id),
  'access_requests', (SELECT coalesce(json_agg(json_build_object('field', a.field, 'value', a.value, 'justification', a.justification, 'status', a.status, 'created_at', a.created_at, 'decided_at', a.decided_at, 'requested_by_them', a.user_id = @user_id, 'decided_by_them', a.decided_by = @user_id) ORDER BY a.created_at), '[]')
      FROM access_requests a WHERE a.user_id = @user_id OR a.decided_by = @user_id),
  'change_requests', (SELECT coalesce(json_agg(json_build_object('kind', c.kind, 'target_id', c.target_id, 'reason', c.reason, 'status', c.status, 'created_at', c.created_at, 'decided_at', c.decided_at, 'authored_by_them', c.author_id = @user_id, 'decided_by_them', c.decided_by = @user_id) ORDER BY c.created_at), '[]')
      FROM change_requests c WHERE c.author_id = @user_id OR c.decided_by = @user_id)
)::jsonb || json_build_object( -- a function takes 100 arguments at most: 50 sections
  'data_access_requests', (SELECT coalesce(json_agg(json_build_object('source', d.name, 'mode', r.mode, 'justification', r.justification, 'status', r.status, 'created_at', r.created_at, 'decided_at', r.decided_at, 'requested_by_them', r.user_id = @user_id, 'decided_by_them', @user_id IN (r.owner_decided_by, r.manager_decided_by)) ORDER BY r.created_at), '[]')
      FROM data_access_requests r JOIN data_sources d ON d.id = r.source_id WHERE @user_id IN (r.user_id, r.owner_decided_by, r.manager_decided_by)),
  'data_access_grants', (SELECT coalesce(json_agg(json_build_object('source', d.name, 'mode', g.mode, 'approved_at', g.approved_at, 'expires_at', g.expires_at, 'revoked_at', g.revoked_at) ORDER BY g.approved_at), '[]')
      FROM data_access_grants g JOIN data_sources d ON d.id = g.source_id WHERE g.user_id = @user_id),
  'tickets', (SELECT coalesce(json_agg(json_build_object('request', l.object_type, 'tool', l.provider, 'number', l.number, 'url', l.url, 'state', l.state, 'created_at', l.created_at, 'requested_by_them', r.requester_id IS NOT DISTINCT FROM @user_id, 'decided_by_them', l.decider_id IS NOT DISTINCT FROM @user_id) ORDER BY l.created_at), '[]')
      FROM ticket_links l LEFT JOIN ticket_requests r ON r.kind = l.object_type AND r.id = l.object_id WHERE @user_id IN (r.requester_id, l.decider_id)),
  'problem_reports', (SELECT coalesce(json_agg(json_build_object('igloo', nullif(p.igloo_name, ''), 'description', p.description, 'diagnostics', CASE WHEN p.user_id = @user_id THEN p.diagnostics END, 'status', p.status, 'created_at', p.created_at, 'closed_at', p.closed_at, 'closed_note', p.closed_note, 'reported_by_them', p.user_id = @user_id, 'closed_by_them', p.closed_by IS NOT DISTINCT FROM @user_id) ORDER BY p.created_at), '[]')
      FROM problem_reports p WHERE @user_id IN (p.user_id, p.closed_by)),
  'overrides', (SELECT coalesce(json_agg(json_build_object('settings', o.fields, 'reason', o.reason, 'expires_at', o.expires_at, 'created_at', o.created_at) ORDER BY o.created_at), '[]')
      FROM user_overrides o WHERE o.user_id = @user_id),
  'access_grants', (SELECT coalesce(json_agg(json_build_object('field', g.field, 'value', g.value, 'created_at', g.created_at, 'expires_at', g.expires_at) ORDER BY g.created_at), '[]')
      FROM grants g WHERE g.user_id = @user_id),
  'role_activations', (SELECT coalesce(json_agg(json_build_object('role', r.name, 'reason', ra.reason, 'activated_at', ra.activated_at, 'expires_at', ra.expires_at) ORDER BY ra.activated_at), '[]')
      FROM role_activations ra JOIN role_assignments a ON a.id = ra.assignment_id JOIN roles r ON r.id = a.role_id WHERE ra.user_id = @user_id),
  'barrier_crossings', (SELECT coalesce(json_agg(json_build_object('barrier', b.name, 'reason', c.reason, 'status', c.status, 'days', c.days, 'created_at', c.created_at, 'decided_at', c.decided_at, 'decision_note', c.decision_note, 'expires_at', c.expires_at, 'requested_by_them', c.user_id = @user_id, 'decided_by_them', c.approved_by = @user_id) ORDER BY c.created_at), '[]')
      FROM barrier_crossings c JOIN barriers b ON b.id = c.barrier_id WHERE c.user_id = @user_id OR c.approved_by = @user_id),
  'access_reviews', (SELECT coalesce(json_agg(json_build_object('campaign', c.name, 'subject_type', i.subject_type, 'group', g.name, 'decision', i.decision, 'reason', i.reason, 'decided_at', i.decided_at, 'about_them', i.user_id = @user_id, 'decided_by_them', i.decided_by = @user_id) ORDER BY c.created_at, i.id), '[]')
      FROM access_review_items i JOIN access_review_campaigns c ON c.id = i.campaign_id LEFT JOIN groups g ON g.id = i.group_id
      WHERE @user_id IN (i.user_id, i.reviewer_id, i.decided_by)),
  'ai_policy_acknowledgements', (SELECT coalesce(json_agg(json_build_object('provider', a.provider_id, 'text', a.text, 'acknowledged_at', a.acknowledged_at) ORDER BY a.acknowledged_at), '[]')
      FROM ai_policy_acks a WHERE a.user_id = @user_id),
  -- Names only: a secret's value, or a source's password, is never exported.
  'personal_secrets', (SELECT coalesce(json_agg(json_build_object('name', p.name, 'description', p.description, 'delivery', p.delivery, 'created_at', p.created_at, 'rotated_at', p.rotated_at, 'expires_at', p.expires_at) ORDER BY p.name), '[]')
      FROM personal_secrets p WHERE p.user_id = @user_id),
  'data_sign_ins', (SELECT coalesce(json_agg(json_build_object('source', d.name, 'username', dc.username, 'updated_at', dc.updated_at) ORDER BY d.name), '[]')
      FROM data_credentials dc JOIN data_sources d ON d.id = dc.source_id WHERE dc.user_id = @user_id),
  'data_credentials_issued', (SELECT coalesce(json_agg(json_build_object('source', d.name, 'purpose', di.purpose, 'issued_at', di.issued_at) ORDER BY di.issued_at), '[]')
      FROM data_credential_issues di JOIN data_sources d ON d.id = di.source_id WHERE di.user_id = @user_id),
  'sign_in_test', (SELECT json_build_object('report', t.report_json, 'tested_at', t.tested_at) FROM sign_in_tests t WHERE t.tested_by = @user_id),
  'azure_devops_link', (SELECT json_build_object('subject', l.subject, 'linked_at', l.linked_at) FROM ado_push_links l WHERE l.user_id = @user_id),
  'saved_configurations', (SELECT coalesce(json_agg(json_build_object('name', x.name, 'kind', x.kind, 'description', x.description, 'settings', x.settings, 'saved_at', x.at) ORDER BY x.at), '[]')
      FROM (SELECT d.name, 'igloo' AS kind, d.description, d.settings_json AS settings, d.created_at AS at FROM igloo_definitions d WHERE d.owner_id = @user_id
            UNION ALL SELECT p.name, 'preset', '', p.settings, p.updated_at FROM igloo_presets p WHERE p.user_id = @user_id) x),
  'muted_notifications', (SELECT coalesce(json_agg(n.kind ORDER BY n.kind), '[]') FROM notification_mutes n WHERE n.user_id = @user_id),
  'invitation', (SELECT coalesce(json_agg(json_build_object('email', p.email_normalised, 'directory_id', p.resolved_oid, 'github_login', p.github_login, 'display_name', p.display_name, 'department', p.department, 'persona', p.persona, 'welcome_note', p.welcome_note, 'note', p.note, 'status', p.status, 'created_at', p.created_at, 'claimed_at', p.claimed_at) ORDER BY p.created_at), '[]')
      FROM pending_users p WHERE p.claimed_user_id = @user_id),
  -- Closed ones only: an open alert would tell who it is about of it.
  'alerts', (SELECT coalesce(json_agg(json_build_object('rule', a.rule_name, 'severity', a.severity, 'igloo', a.subject_json->>'igloo_name', 'what', a.evidence_json->>'summary', 'status', a.status, 'times', a.count, 'first_at', a.first_at, 'last_at', a.last_at) ORDER BY a.first_at), '[]')
      FROM alerts a WHERE a.user_id = @user_id AND a.status IN ('resolved', 'false_positive')),
  'sign_in_places', (SELECT coalesce(json_agg(json_build_object('at', e.at, 'provider', e.provider, 'network', e.network, 'country', nullif(e.country, '')) ORDER BY e.at), '[]')
      FROM sign_in_events e WHERE e.user_id = @user_id),
  'usage', (SELECT coalesce(json_agg(json_build_object('day', x.day, 'egress_connections', x.connections, 'egress_bytes_up', x.up, 'egress_bytes_down', x.down) ORDER BY x.day), '[]')
      FROM (SELECT date_trunc('day', e.at)::date AS day, sum(e.connections) AS connections, sum(e.bytes_up) AS up, sum(e.bytes_down) AS down
            FROM (SELECT minute AS at, connections, bytes_up, bytes_down FROM egress_usage WHERE user_id = @user_id
                  UNION ALL SELECT hour, connections, bytes_up, bytes_down FROM egress_usage_hours WHERE user_id = @user_id) e GROUP BY 1) x),
  'metered', (SELECT coalesce(json_agg(json_build_object('day', x.day, 'igloo', x.igloo, 'cost_centre', x.cost_centre, 'core_hours', x.cores, 'core_hours_used', x.used, 'memory_gb_hours', x.memory, 'disk_gb_hours', x.disk, 'job_hours', x.jobs) ORDER BY x.day, x.igloo), '[]')
      FROM (SELECT date_trunc('day', h.hour)::date AS day, h.igloo_name AS igloo, h.cost_centre, sum(h.cpu_core_hours_alloc) AS cores, sum(h.cpu_core_hours_used) AS used,
                   sum(h.mem_gb_hours_alloc) AS memory, sum(h.disk_gb_hours_rootfs + h.disk_gb_hours_snapshots) AS disk, sum(h.job_hours) AS jobs
            FROM usage_hourly h WHERE h.user_id = @user_id GROUP BY 1, 2, 3) x),
  'connection_log', (SELECT coalesce(json_agg(json_build_object('day', x.day, 'host', x.host, 'port', x.port, 'refused_because', x.reason, 'connections', x.count) ORDER BY x.day, x.host, x.port, x.reason), '[]')
      FROM (SELECT date_trunc('day', ed.minute)::date AS day, ed.host, ed.port, ed.reason, sum(ed.count) AS count
            FROM egress_decisions ed WHERE ed.user_id = @user_id GROUP BY 1, 2, 3, 4) x),
  'data_usage', (SELECT coalesce(json_agg(json_build_object('day', x.day, 'source', x.source, 'connections', x.connections, 'bytes_up', x.up, 'bytes_down', x.down) ORDER BY x.day, x.source), '[]')
      FROM (SELECT date_trunc('day', du.hour)::date AS day, s.name AS source, sum(du.connections) AS connections, sum(du.bytes_up) AS up, sum(du.bytes_down) AS down
            FROM data_usage du JOIN data_sources s ON s.id = du.source_id WHERE du.user_id = @user_id GROUP BY 1, 2) x),
  'notifications', (SELECT coalesce(json_agg(json_build_object('kind', n.kind, 'title', n.title, 'body', n.body, 'created_at', n.created_at, 'read_at', n.read_at) ORDER BY n.created_at), '[]')
      FROM notifications n WHERE n.user_id = @user_id),
  'shares', (SELECT coalesce(json_agg(json_build_object('igloo', i.name, 'given', i.owner_id = @user_id, 'person', u.display_name, 'message', s.message, 'created_at', s.created_at, 'expires_at', s.expires_at, 'last_viewed_at', s.last_viewed_at) ORDER BY s.created_at), '[]')
      FROM shares s JOIN igloos i ON i.id = s.igloo_id JOIN users u ON u.id = CASE WHEN i.owner_id = @user_id THEN s.grantee_user_id ELSE i.owner_id END WHERE i.owner_id = @user_id OR s.grantee_user_id = @user_id),
  'collaborations', (SELECT coalesce(json_agg(json_build_object('igloo', x.igloo, 'invited_by', x.owner, 'guest', x.guest, 'role', x.role, 'reason', x.reason, 'status', x.status, 'at', x.at) ORDER BY x.at), '[]')
      FROM (SELECT i.name AS igloo, o.display_name AS owner, g.display_name AS guest, p.role, '' AS reason, CASE WHEN p.joined_at IS NULL THEN 'invited' ELSE 'joined' END AS status, p.invited_at AS at
            FROM collab_participants p JOIN collab_sessions c ON c.id = p.session_id JOIN igloos i ON i.id = c.igloo_id JOIN users o ON o.id = i.owner_id JOIN users g ON g.id = p.user_id WHERE @user_id IN (i.owner_id, p.user_id)
            UNION ALL SELECT i.name, o.display_name, g.display_name, q.role, q.reason, q.status, q.created_at
            FROM collab_requests q JOIN igloos i ON i.id = q.igloo_id JOIN users o ON o.id = q.requester_id JOIN users g ON g.id = q.user_id WHERE @user_id IN (q.requester_id, q.user_id)) x),
  'support_access', (SELECT coalesce(json_agg(json_build_object('igloo_id', s.igloo_id, 'level', s.level, 'reason', s.reason, 'created_at', s.created_at, 'expires_at', s.expires_at) ORDER BY s.created_at), '[]')
      FROM support_sessions s WHERE s.user_id = @user_id),
  'hosted_sites', (SELECT coalesce(json_agg(json_build_object('name', s.name, 'type', s.type, 'exposure', s.exposure, 'state', s.state, 'created_at', s.created_at, 'ended_at', s.ended_at) ORDER BY s.created_at), '[]')
      FROM sites s WHERE s.owner_id = @user_id),
  'sites_visited', (SELECT coalesce(json_agg(json_build_object('site', s.name, 'first_seen', v.first_seen, 'last_seen', v.last_seen, 'requests', v.requests) ORDER BY v.last_seen), '[]')
      FROM site_viewers v JOIN sites s ON s.id = v.site_id WHERE v.user_id = @user_id)
)::jsonb)::jsonb AS data;

-- name: ErasureBlockers :many
-- What stops a person's erasure (spec §21.1): an igloo on legal hold, what was
-- recorded of them in an igloo of someone else's that a hold covers, an igloo
-- under investigation (quarantined), an alert about them nobody closed, a full export of an igloo of theirs (Proxmox may have finished the file of a failed one), a team template being made from an igloo of theirs, an igloo in use (running, queued or
-- busy: its owner saves, transfers or stops it first), a break-glass account, groups or projects they own.
SELECT 'legal_hold'::text AS code, i.name FROM igloos i WHERE i.owner_id = @user_id AND i.legal_hold
UNION ALL
(SELECT 'held_record', d.igloo_name FROM desktop_sessions d JOIN igloos h ON h.legal_hold AND (h.id = d.igloo_id OR h.owner_id = d.owner_id)
 WHERE @user_id IN (d.owner_id, d.user_id) AND h.owner_id <> @user_id
 UNION
 SELECT 'held_record', e.igloo_name FROM command_events e JOIN igloos h ON h.legal_hold AND h.id = e.igloo_id
 WHERE e.user_id = @user_id AND h.owner_id <> @user_id)
UNION ALL
SELECT 'investigation', i.name FROM igloos i WHERE i.owner_id = @user_id AND i.quarantine_json <> '{}'::jsonb
UNION ALL
SELECT 'open_alert', a.rule_name FROM alerts a WHERE a.user_id = @user_id AND a.status IN ('open', 'acknowledged')
UNION ALL
SELECT 'igloo_export', e.igloo_name FROM igloo_exports e WHERE e.owner_id = @user_id
UNION ALL
SELECT 'active_igloo', i.name FROM igloos i WHERE i.owner_id = @user_id AND i.status NOT IN ('stopped', 'saved', 'archived', 'error', 'deleting')
  AND NOT i.legal_hold AND i.quarantine_json = '{}'::jsonb
UNION ALL
SELECT 'template_publish', p.name FROM template_publishes p WHERE p.requested_by = @user_id
  AND (p.ended_at IS NULL OR p.copy_vmid IS NOT NULL OR p.status <> 'published' AND p.template_vmid IS NOT NULL)
UNION ALL
SELECT 'break_glass', '' FROM break_glass b WHERE b.user_id = @user_id
UNION ALL
SELECT 'group_owner', g.name FROM group_owners o JOIN groups g ON g.id = o.group_id WHERE o.user_id = @user_id
UNION ALL
SELECT 'project_owner', p.name FROM projects p WHERE p.owner_id = @user_id
ORDER BY 1, 2;

-- name: StartErasure :execrows
INSERT INTO privacy_erasures (user_id, requested_by, requested_at) VALUES (@user_id, @requested_by, @now)
ON CONFLICT (user_id) DO NOTHING;

-- name: OpenErasures :many
SELECT * FROM privacy_erasures WHERE finished_at IS NULL ORDER BY requested_at;

-- name: GetErasure :one
SELECT * FROM privacy_erasures WHERE user_id = @user_id;

-- name: Erasures :many
SELECT * FROM privacy_erasures ORDER BY requested_at DESC LIMIT @max_rows;

-- name: FinishErasure :exec
UPDATE privacy_erasures SET finished_at = @now, certificate = @certificate WHERE user_id = @user_id;

-- name: IgloosToErase :many
-- A person's igloos and their state, for an erasure to delete.
SELECT id, status, legal_hold FROM igloos WHERE owner_id = @user_id;

-- name: MyIglooMonitoring :many
-- The monitoring that applies to each of a person's igloos (spec §21.1):
-- what its settings say about command audit and recording, and how many
-- times an admin opened its workspace logs, without security investigations,
-- which the owner is not told of (spec §19.5). On Windows either setting records
-- both (spec §12.18).
SELECT i.id, i.name,
       (CASE WHEN i.workspace_kind = 'vm_windows' AND i.settings_json->>'audit.session_recording' = 'on' THEN 'commands' ELSE coalesce(i.settings_json->>'audit.command_audit', 'off') END)::text AS command_audit,
       (CASE WHEN i.workspace_kind = 'vm_windows' AND (i.settings_json->>'audit.session_recording' = 'on' OR i.settings_json->>'audit.command_audit' = 'commands')
             THEN 'on' ELSE 'off' END)::text AS session_recording,
       (SELECT count(*) FROM audit_events a WHERE a.action = 'workspace_logs.open' AND a.target_type = 'igloo' AND a.target_id = i.id::text
          AND coalesce(a.details_json->>'security_investigation', 'false') <> 'true')::bigint AS log_reads
FROM igloos i WHERE i.owner_id = @user_id ORDER BY i.name;

-- name: InsertPrivacyExport :one
INSERT INTO privacy_exports (subject_id, requested_by, file_name, expires_at)
VALUES (@subject_id, @requested_by, @file_name, @expires_at) RETURNING *;

-- name: PrivacyExport :one
-- An export its requester may still download.
SELECT * FROM privacy_exports WHERE id = @id AND requested_by = @requested_by AND expires_at > @now;

-- name: DeletePrivacyExport :execrows
DELETE FROM privacy_exports WHERE id = @id;

-- name: ExpirePrivacyExports :many
-- Drops the expired exports and returns the ids of the rest.
WITH gone AS (DELETE FROM privacy_exports WHERE expires_at <= @now::timestamptz)
SELECT id FROM privacy_exports WHERE expires_at > @now::timestamptz;
