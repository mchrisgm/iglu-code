-- name: LiveIgloos :many
-- Every igloo with what the live console shows of it (spec §19.5), read on
-- each tick of the fast sampler while a console is open.
SELECT i.id, i.name, i.status, i.workspace_kind, i.template_id, i.template_version, i.node,
       coalesce(host(i.ip), '')::text AS ip, coalesce(i.vmid, 0)::int AS vmid,
       i.last_active_at, i.legal_hold, i.practice, (i.quarantine_json <> '{}'::jsonb)::bool AS quarantined,
       i.owner_id, u.display_name AS owner_name,
       -- The owner's groups, primary first: direct memberships by when they
       -- began, then groups held through Entra or GitHub by name (D-311).
       -- Built-in groups such as Everyone tell an admin nothing and are left out.
       coalesce((SELECT array_agg(g.id ORDER BY m.added_at NULLS LAST, g.name, g.id)
                 FROM member_groups_of(i.owner_id) AS mg(id)
                 JOIN groups g ON g.id = mg.id AND NOT g.is_builtin
                 LEFT JOIN group_members m ON m.group_id = g.id AND m.user_id = i.owner_id),
                '{}')::uuid[] AS group_ids,
       coalesce((SELECT array_agg(g.name ORDER BY m.added_at NULLS LAST, g.name, g.id)
                 FROM member_groups_of(i.owner_id) AS mg(id)
                 JOIN groups g ON g.id = mg.id AND NOT g.is_builtin
                 LEFT JOIN group_members m ON m.group_id = g.id AND m.user_id = i.owner_id),
                '{}')::text[] AS group_names,
       -- The columns that came with later rows (26g): apps, GPUs, data
       -- sources (PROD shown red), live sites, and the template and setup flags.
       i.apps_json, CASE WHEN i.status IN ('waiting', 'stopped', 'saved', 'archived') THEN 0 ELSE coalesce((i.gpu_json->>'count')::int, 0) END::int AS gpus,
       coalesce((SELECT json_agg(json_build_object('slug', d.slug, 'name', d.name, 'prod', d.environment = 'prod') ORDER BY d.name)
                 FROM data_attachments a JOIN data_sources d ON d.id = a.source_id WHERE a.igloo_id = i.id), '[]')::jsonb AS data_sources,
       coalesce((SELECT json_agg(json_build_object('id', s.id, 'name', s.name, 'exposure', s.exposure, 'state', s.state) ORDER BY s.name)
                 FROM sites s WHERE s.igloo_id = i.id AND s.ended_at IS NULL), '[]')::jsonb AS sites,
       -- The iglu command's open tunnels, by the port or site they reach
       -- (§24.7), the SSH gateway's connections (§26.3), and Windows desktops
       -- (§12.18), which support staff may have open too.
       coalesce((SELECT json_agg(json_build_object('kind', t.kind, 'id', t.id, 'app', CASE t.kind WHEN 'ssh' THEN 'SSH' WHEN 'desktop' THEN 'desktop' ELSE coalesce(ts.name, 'port ' || t.port, 'a site') END,
                         'since', t.opened_at, 'userId', t.user_id, 'user', tu.display_name) ORDER BY t.opened_at, t.id)
                 FROM tunnels t JOIN users tu ON tu.id = t.user_id LEFT JOIN sites ts ON ts.id = t.site_id WHERE t.igloo_id = i.id AND t.closed_at IS NULL), '[]')::jsonb AS tunnels,
       -- The guests who joined a session in it (§12.19), by what they may do.
       coalesce((SELECT json_agg(json_build_object('kind', 'collaboration', 'id', c.id, 'app', p.role, 'since', p.joined_at, 'userId', p.user_id, 'user', gu.display_name) ORDER BY p.joined_at, p.user_id)
                 FROM collab_sessions c JOIN collab_participants p ON p.session_id = c.id JOIN users gu ON gu.id = p.user_id WHERE c.igloo_id = i.id AND p.joined_at IS NOT NULL), '[]')::jsonb AS guests,
       coalesce((SELECT json_agg(json_build_object('run', r.id, 'name', j.name, 'since', r.started_at) ORDER BY r.started_at, r.id)
                 FROM job_runs r JOIN jobs j ON j.id = r.job_id WHERE r.igloo_id = i.id AND r.status = 'running'), '[]')::jsonb AS jobs,
       EXISTS (SELECT 1 FROM templates mine JOIN templates n ON n.id = mine.id AND n.status = 'current' AND n.built_at > mine.built_at
               WHERE mine.id = i.template_id AND mine.version = i.template_version)::bool AS update_available,
       EXISTS (SELECT 1 FROM templates t WHERE t.id = i.template_id AND t.version = i.template_version AND t.status = 'blocked')::bool AS template_blocked,
       -- Setup failed: a setup step of the igloo's repository did, or its latest clone.
       (EXISTS (SELECT 1 FROM igloo_setup s WHERE s.igloo_id = i.id AND s.state = 'failed') OR coalesce((SELECT e.kind = 'clone.failed' FROM igloo_events e WHERE e.igloo_id = i.id AND e.kind IN ('clone.done', 'clone.failed')
                 ORDER BY e.ts DESC, e.id DESC LIMIT 1), false))::bool AS setup_failed
FROM igloos i
JOIN users u ON u.id = i.owner_id
ORDER BY i.name, i.id;

-- name: OwnersInReach :many
-- The owners of igloos that a role limited to some cost centres or groups
-- reaches, by the same rule as ListUsers.
SELECT DISTINCT i.owner_id
FROM igloos i
JOIN users u ON u.id = i.owner_id
WHERE @everywhere::bool OR u.cost_centre = ANY(@cost_centres::text[])
   OR EXISTS (SELECT 1 FROM member_groups_of(u.id) AS g WHERE g = ANY(@groups::uuid[]));

-- name: LoginsSince :one
-- Successful sign-ins since a time, for the live console's header.
SELECT count(*)::int FROM audit_events
WHERE action IN ('auth.login', 'auth.break_glass') AND outcome = 'success' AND ts >= @since::timestamptz;

-- name: LiveIglooData :many
SELECT d.slug, d.name, (d.environment = 'prod')::bool AS prod, a.mode,
       coalesce((SELECT sum(u.connections) FROM data_usage u
                 WHERE u.igloo_id = a.igloo_id AND u.source_id = a.source_id AND u.hour >= @since), 0)::bigint AS connections
FROM data_attachments a JOIN data_sources d ON d.id = a.source_id
WHERE a.igloo_id = @igloo_id
ORDER BY d.name;

-- name: LiveIglooSites :many
SELECT s.id, s.name, s.exposure, s.state,
       coalesce(sum(h.requests), 0)::bigint AS requests, coalesce(sum(h.errors), 0)::bigint AS errors
FROM sites s LEFT JOIN site_request_hours h ON h.site_id = s.id AND h.hour >= @since
WHERE s.igloo_id = @igloo_id AND s.ended_at IS NULL
GROUP BY s.id
ORDER BY s.name;

-- name: LiveFeed :many
-- What people and Iglu did after an audit event, up to another, for the live
-- console's events feed (spec §19.5): each with its object's name and the
-- person it concerns, for whoever the viewer's role reaches. Freezes and
-- emergency stops name nobody, so every viewer sees them; an event about
-- nobody known, such as a change request, is for a role without limits. An
-- alert is for whoever may read alerts, by their reach for that.
WITH recent AS (
    SELECT e.id, e.ts, e.action, e.target_type, e.target_id, e.details_json,
           coalesce(i.name, s.name, al.rule_name || coalesce(' on ' || nullif(al.subject_json ->> 'igloo_name', ''), ''), d.details_name, '') AS name,
           coalesce(alert_shown(al.user_id, al.igloo_id, al.subject_json, @viewer::uuid, @alerts_everywhere::bool, @alert_cost_centres::text[], @alert_groups::uuid[], @alert_barred::uuid[], @alert_opened::uuid[]) AND al.id IS NOT NULL, false) AS alert_shown,
           coalesce(i.owner_id, s.owner_id, a.user_id, r.user_id, w.requester_id) AS person
    FROM audit_events e
    CROSS JOIN LATERAL (SELECT coalesce(e.details_json->>'name', e.details_json->>'igloo_name') AS details_name) d
    LEFT JOIN igloos i ON i.id = CASE WHEN e.target_type = 'igloo' THEN e.target_id::uuid END
    LEFT JOIN sites s ON s.id = CASE WHEN e.target_type = 'site' THEN e.target_id::uuid END
    LEFT JOIN access_requests a ON a.id = CASE WHEN e.target_type = 'access_request' THEN e.target_id::uuid END
    LEFT JOIN data_access_requests r ON r.id = CASE WHEN e.target_type = 'data_access_request' THEN e.target_id::uuid END
    LEFT JOIN download_requests w ON w.id = CASE WHEN e.target_type = 'download' THEN e.target_id::uuid END
    LEFT JOIN alerts al ON al.id = CASE WHEN e.target_type = 'alert' THEN e.target_id::uuid END
    WHERE e.id > @after AND e.id <= @upto AND e.outcome = 'success' AND e.action = ANY(@actions::text[])
)
SELECT recent.id, recent.ts, recent.action, recent.target_type, recent.target_id, recent.details_json, recent.name::text AS name
FROM recent
LEFT JOIN users u ON u.id = recent.person
WHERE recent.target_type IN ('freeze', 'emergency_stop')
   OR CASE WHEN recent.target_type = 'alert' THEN recent.alert_shown
           WHEN u.id IS NULL
           THEN @everywhere::bool AND (recent.target_type = 'change_request' OR cardinality(@barred::uuid[]) = 0)
           ELSE u.id <> ALL(@barred::uuid[])
                AND (@everywhere::bool OR u.cost_centre = ANY(@cost_centres::text[])
                     OR EXISTS (SELECT 1 FROM member_groups_of(u.id) AS g WHERE g = ANY(@groups::uuid[])))
      END
ORDER BY recent.id;
