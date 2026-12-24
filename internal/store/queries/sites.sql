-- name: InsertSite :one
INSERT INTO sites (igloo_id, owner_id, name, type, port, folder, relay_port, static_port, process_json, exposure, audience_json,
    expires_at, keep_awake, wake_on_request, health_path, pass_identity, allow_embed, csp_sources, state, include_collaborators, index_file, spa_fallback)
VALUES (@igloo_id, @owner_id, @name, @type, @port, @folder, @relay_port, @static_port, @process_json, @exposure, @audience_json,
    @expires_at, @keep_awake, @wake_on_request, @health_path, @pass_identity, @allow_embed, @csp_sources, @state, @include_collaborators, @index_file, @spa_fallback)
RETURNING *;

-- name: SiteByID :one
SELECT * FROM sites WHERE id = @id;

-- name: SiteByIDForUpdate :one
SELECT * FROM sites WHERE id = @id FOR UPDATE;

-- name: SitesOfIgloo :many
SELECT * FROM sites WHERE igloo_id = @igloo_id AND ended_at IS NULL ORDER BY name;

-- name: LiveSites :many
-- Every site that has not ended: the edge's route table and the reconciler.
SELECT * FROM sites WHERE ended_at IS NULL ORDER BY name;

-- name: CountSitesOf :one
SELECT count(*) FROM sites WHERE owner_id = @owner_id AND ended_at IS NULL;

-- name: SitePortsOfIgloo :many
SELECT relay_port, static_port FROM sites WHERE igloo_id = @igloo_id AND ended_at IS NULL;

-- name: UpdateSite :one
-- An owner's or an admin's change; updated_at moves the edge's route on.
UPDATE sites SET name = @name, port = @port, folder = @folder, relay_port = @relay_port, static_port = @static_port,
    process_json = @process_json, exposure = @exposure, audience_json = @audience_json, expires_at = @expires_at,
    keep_awake = @keep_awake, wake_on_request = @wake_on_request, health_path = @health_path, pass_identity = @pass_identity,
    allow_embed = @allow_embed, csp_sources = @csp_sources, warned_at = @warned_at,
    include_collaborators = @include_collaborators,
    index_file = @index_file, spa_fallback = @spa_fallback, updated_at = now()
WHERE id = @id AND ended_at IS NULL
RETURNING *;

-- name: SetSiteState :one
-- A site that is suspended while it is paused remembers the pause.
UPDATE sites SET state = @state, state_reason = @state_reason, health_failures = @health_failures, updated_at = now(),
    was_paused = @state = 'suspended' AND (state = 'paused' OR was_paused)
WHERE id = @id AND ended_at IS NULL
RETURNING *;

-- name: EndSite :one
-- Revoked or expired: the name goes on cooldown in the same transaction.
UPDATE sites SET state = @state, state_reason = @state_reason, ended_at = now(), updated_at = now()
WHERE id = @id AND ended_at IS NULL
RETURNING *;

-- name: SetSiteVersion :one
UPDATE sites SET live_version = @live_version, updated_at = now() WHERE id = @id AND ended_at IS NULL RETURNING *;

-- name: SetSiteWarned :exec
UPDATE sites SET warned_at = now() WHERE id = @id;

-- name: SiteName :one
SELECT * FROM site_names WHERE name = @name;

-- name: DeleteSiteName :execrows
DELETE FROM site_names WHERE name = @name;

-- name: DeleteSiteRedirect :exec
-- A name taken into use stops redirecting. An admin's reservation stays.
DELETE FROM site_names WHERE name = @name AND kind = 'redirect';

-- name: CoolSiteRedirects :exec
-- An ending site's old names are held like its own, and outlive its row.
UPDATE site_names SET kind = 'cooldown', site_id = NULL, until = GREATEST(until, @until::timestamptz), reason = 'the site ended'
WHERE site_id = @site_id AND kind = 'redirect';

-- name: DeleteEndedSiteNames :exec
-- Redirects and cooldowns past their end free the name.
DELETE FROM site_names WHERE kind <> 'reserved' AND until <= @now;

-- name: PutSiteName :exec
INSERT INTO site_names (name, kind, site_id, owner_group, reason, created_by, until)
VALUES (@name, @kind, @site_id, @owner_group, @reason, @created_by, @until)
ON CONFLICT (name) DO UPDATE SET kind = EXCLUDED.kind, site_id = EXCLUDED.site_id, owner_group = EXCLUDED.owner_group,
    reason = EXCLUDED.reason, created_by = EXCLUDED.created_by, until = EXCLUDED.until, created_at = now()
-- A site's redirect or cooldown never replaces an admin's reservation.
WHERE site_names.kind <> 'reserved' OR EXCLUDED.kind = 'reserved';

-- name: ListSiteNames :many
SELECT n.*, g.name AS group_name FROM site_names n LEFT JOIN groups g ON g.id = n.owner_group
WHERE n.until IS NULL OR n.until > @now ORDER BY n.kind, n.name;

-- name: Redirects :many
SELECT n.name, s.name AS target FROM site_names n JOIN sites s ON s.id = n.site_id
WHERE n.kind = 'redirect' AND n.until > @now AND s.ended_at IS NULL;

-- name: InsertSiteTicket :exec
INSERT INTO site_tickets (hash, site_id, user_id, session_hash, agent_hash, inspect, next, expires_at)
VALUES (@hash, @site_id, @user_id, @session_hash, @agent_hash, @inspect, @next, @expires_at);

-- name: DeleteExpiredSiteTickets :exec
DELETE FROM site_tickets WHERE expires_at <= @now;

-- name: BurnSiteTicket :one
DELETE FROM site_tickets WHERE hash = @hash AND expires_at > @now
RETURNING site_id, user_id, session_hash, agent_hash, inspect, next;

-- name: InsertSiteSession :exec
INSERT INTO site_sessions (hash, site_id, user_id, session_hash, inspect, expires_at)
VALUES (@hash, @site_id, @user_id, @session_hash, @inspect, @expires_at);

-- name: DeleteExpiredSiteSessions :exec
DELETE FROM site_sessions WHERE expires_at <= @now;

-- name: SiteSession :one
SELECT site_id, user_id, session_hash, inspect FROM site_sessions WHERE hash = @hash AND expires_at > @now;

-- name: CountSiteVisit :exec
-- One request by a viewer: their row and the hour's counts.
WITH v AS (
    INSERT INTO site_viewers (site_id, user_id, first_seen, last_seen, requests, unsummed)
    VALUES (@site_id, @user_id, @at, @at, @requests, @requests)
    ON CONFLICT (site_id, user_id) DO UPDATE SET last_seen = GREATEST(site_viewers.last_seen, EXCLUDED.last_seen),
        requests = site_viewers.requests + EXCLUDED.requests, unsummed = site_viewers.unsummed + EXCLUDED.unsummed
)
INSERT INTO site_request_hours (site_id, hour, requests, errors, bytes)
VALUES (@site_id, date_trunc('hour', @at::timestamptz), @requests, @errors, @bytes)
ON CONFLICT (site_id, hour) DO UPDATE SET requests = site_request_hours.requests + EXCLUDED.requests,
    errors = site_request_hours.errors + EXCLUDED.errors, bytes = site_request_hours.bytes + EXCLUDED.bytes, updated_at = now();

-- name: SiteViewers :many
SELECT v.user_id, u.display_name, v.first_seen, v.last_seen, v.requests
FROM site_viewers v JOIN users u ON u.id = v.user_id WHERE v.site_id = @site_id ORDER BY v.last_seen DESC LIMIT 200;

-- name: SiteHours :many
SELECT hour, requests, errors FROM site_request_hours WHERE site_id = @site_id AND hour > @since ORDER BY hour;

-- name: DeleteSiteHoursBefore :exec
DELETE FROM site_request_hours WHERE hour < @before;

-- name: TakeSiteSummaries :many
-- The daily access summary per viewer (spec §24.6): what each viewer did
-- since the last one, taken once.
-- The rows are locked as they are read, so a second server doing the same waits
-- and then finds nothing left.
WITH old AS (SELECT site_id, user_id, unsummed FROM site_viewers WHERE unsummed > 0 FOR UPDATE)
UPDATE site_viewers v SET unsummed = 0 FROM old
WHERE v.site_id = old.site_id AND v.user_id = old.user_id
RETURNING v.site_id, v.user_id, old.unsummed AS requests, v.last_seen;

-- name: RecentViewerCounts :many
-- Viewers in the last 7 days, per site, for Admin → Hosting.
SELECT site_id, count(*)::integer AS viewers FROM site_viewers WHERE last_seen > @since GROUP BY site_id;

-- name: InsertSiteVersion :exec
INSERT INTO site_versions (site_id, number, files, bytes, manifest, created_by)
VALUES (@site_id, @number, @files, @bytes, @manifest, @created_by);

-- name: SiteVersions :many
SELECT v.site_id, v.number, v.files, v.bytes, v.manifest, v.created_by, v.created_at, u.display_name AS created_by_name
FROM site_versions v LEFT JOIN users u ON u.id = v.created_by WHERE v.site_id = @site_id ORDER BY v.number DESC;

-- name: NextSiteVersion :one
SELECT COALESCE(max(number), 0)::integer + 1 FROM site_versions WHERE site_id = @site_id;

-- name: SiteByName :one
SELECT * FROM sites WHERE name = @name AND ended_at IS NULL;

-- name: CountActiveUsersIn :one
SELECT count(*) FROM users WHERE id = ANY(@ids::uuid[]) AND status = 'active';

-- name: PresentAudience :many
-- Those of the people and groups a site names who are active and still there.
SELECT u.id::text FROM users u WHERE u.id = ANY(@users::uuid[]) AND u.status = 'active'
UNION ALL SELECT g.id::text FROM groups g WHERE g.id = ANY(@groups::uuid[]);

-- name: CountGroupsIn :one
SELECT count(*) FROM groups WHERE id = ANY(@ids::uuid[]);

-- name: AdminSites :many
-- The sites a role reaches, by the same rule as ListUsers.
SELECT sqlc.embed(s), u.display_name AS owner_name, i.name AS igloo_name,
    EXISTS (SELECT 1 FROM data_attachments a JOIN data_sources d ON d.id = a.source_id
        WHERE a.igloo_id = i.id AND d.classification IN ('confidential', 'restricted'))::boolean AS sensitive_data,
    coalesce(p.name, '')::text AS project_name
FROM sites s JOIN users u ON u.id = s.owner_id JOIN igloos i ON i.id = s.igloo_id LEFT JOIN projects p ON p.id = i.project_id
WHERE s.ended_at IS NULL
  AND (@everywhere::bool OR u.cost_centre = ANY(@cost_centres::text[])
       OR EXISTS (SELECT 1 FROM member_groups_of(u.id) AS g WHERE g = ANY(@groups::uuid[])))
ORDER BY s.name;

-- name: IglooUnderStop :one
-- Whether an emergency stop that is not yet lifted covered the igloo (spec §24.6).
SELECT EXISTS (SELECT 1 FROM ops_stop_items i JOIN ops_freezes f ON f.stop_id = i.stop_id
    WHERE i.igloo_id = @igloo_id AND f.lifted_at IS NULL)::boolean;

-- name: IsProjectMember :one
SELECT EXISTS (SELECT 1 FROM project_members WHERE project_id = @project_id AND user_id = @user_id)::boolean;

-- name: SiteViewer :one
-- A viewer's name, status and sign-in name at the company sign-in (spec §24.3, §24.6).
SELECT u.display_name, u.status,
    COALESCE((SELECT i.login FROM identities i WHERE i.user_id = u.id AND i.provider = (SELECT company_provider()) AND i.status = 'active'
        ORDER BY i.linked_at LIMIT 1), '')::text AS upn
FROM users u WHERE u.id = @id;

-- name: PutSiteBlob :exec
INSERT INTO site_blobs (site_id, sha256, size, sealed) VALUES (@site_id, @sha256, @size, @sealed)
ON CONFLICT (site_id, sha256) DO NOTHING;

-- name: SiteBlob :one
SELECT sealed FROM site_blobs WHERE site_id = @site_id AND sha256 = @sha256;

-- name: SiteVersion :one
SELECT * FROM site_versions WHERE site_id = @site_id AND number = @number;

-- name: PruneSiteVersions :exec
-- Keeps a site's newest versions and the live one.
DELETE FROM site_versions v WHERE v.site_id = @site_id AND v.number <> @live
  AND v.number NOT IN (SELECT number FROM site_versions WHERE site_id = @site_id ORDER BY number DESC LIMIT @keep);

-- name: MissingSiteBlobs :one
-- Whether the site lacks any of these files (hex SHA-256).
SELECT EXISTS (SELECT 1 FROM unnest(@sha256::text[]) h
  WHERE NOT EXISTS (SELECT 1 FROM site_blobs b WHERE b.site_id = @site_id AND b.sha256 = decode(h, 'hex')));

-- name: PruneSiteBlobs :exec
-- Drops the files no kept version names, and all those of an ended site.
DELETE FROM site_blobs b USING sites s WHERE s.id = b.site_id AND b.site_id = @site_id AND (s.ended_at IS NOT NULL OR NOT EXISTS (
  SELECT 1 FROM site_versions v, jsonb_array_elements(v.manifest) m
  WHERE v.site_id = b.site_id AND m->>'sha256' = encode(b.sha256, 'hex')));

-- name: DeleteSiteBlobs :exec
DELETE FROM site_blobs WHERE site_id = @site_id;

-- name: ClaimSiteHealth :execrows
-- One server checks a site once per interval: no row comes back to the others.
INSERT INTO site_health_checks (site_id, checked_at) VALUES (@site_id, @now)
ON CONFLICT (site_id) DO UPDATE SET checked_at = EXCLUDED.checked_at
WHERE site_health_checks.checked_at <= @due;

-- name: DeleteSiteHealthCheck :exec
DELETE FROM site_health_checks WHERE site_id = @site_id;

-- name: SetSiteHealth :execrows
-- The health checker's verdict, unless the site was paused, suspended or
-- ended meanwhile.
UPDATE sites SET state = @state, health_failures = @health_failures, updated_at = now()
WHERE id = @id AND ended_at IS NULL AND state IN ('starting', 'live', 'down', 'asleep', 'waking') AND (state <> @state OR health_failures <> @health_failures);

-- name: IglooKeptAwake :one
-- Whether a shared site keeps its igloo from its idle stop (spec §24.5), or
-- a private one where those count.
SELECT EXISTS (SELECT 1 FROM sites WHERE igloo_id = @igloo_id AND ended_at IS NULL AND keep_awake
    AND (@private::boolean OR exposure <> 'private' OR include_collaborators) AND state NOT IN ('paused', 'suspended'))::boolean;


-- name: SharedSiteCandidates :many
-- Sites of others whose own exposure and audience reach this person (the
-- "Shared with me" page). The limits and barriers on top are MayView's.
SELECT sqlc.embed(sites), u.display_name AS owner_name
FROM sites JOIN users u ON u.id = sites.owner_id JOIN igloos ig ON ig.id = sites.igloo_id
WHERE sites.ended_at IS NULL AND sites.owner_id <> @viewer
  AND (sites.exposure = 'firm'
       OR sites.include_collaborators AND EXISTS (SELECT 1 FROM project_members m WHERE m.project_id = ig.project_id AND m.user_id = @viewer)
       OR sites.exposure = 'iglu_users' AND (jsonb_exists(sites.audience_json->'users', @viewer_id::text) OR jsonb_exists_any(sites.audience_json->'groups', @groups::text[])))
ORDER BY sites.name;
