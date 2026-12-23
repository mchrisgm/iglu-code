-- +goose Up
-- Live collaboration (spec §12.19): who works or watches in whose igloo now. A
-- session that ends is deleted; the audit log keeps what happened. Expand only.
CREATE TABLE collab_sessions (
    id         uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    igloo_id   uuid        NOT NULL UNIQUE REFERENCES igloos (id) ON DELETE CASCADE,
    started_at timestamptz NOT NULL,
    -- The longest it may last: collab.max_minutes when it started.
    ends_at    timestamptz NOT NULL CHECK (ends_at > started_at)
);

CREATE TABLE collab_participants (
    session_id uuid        NOT NULL REFERENCES collab_sessions (id) ON DELETE CASCADE,
    user_id    uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    role       text        NOT NULL CHECK (role IN ('watch', 'pair')),
    invited_at timestamptz NOT NULL,
    ends_at    timestamptz NOT NULL,
    -- Null until they join, and again once they leave. seen_at is when they last
    -- had something of the igloo open.
    joined_at  timestamptz,
    seen_at    timestamptz,
    PRIMARY KEY (session_id, user_id)
);
CREATE INDEX collab_participants_user ON collab_participants (user_id);

-- Invitations to someone outside the owner's groups, which can wait for a
-- ticket (spec §13.5). An approved one can be used for a week; one that was sent
-- needed no decision.
CREATE TABLE collab_requests (
    id           uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    igloo_id     uuid        NOT NULL REFERENCES igloos (id) ON DELETE CASCADE,
    requester_id uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    user_id      uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    role         text        NOT NULL CHECK (role IN ('watch', 'pair')),
    minutes      integer     NOT NULL CHECK (minutes > 0),
    reason       text        NOT NULL DEFAULT '',
    status       text        NOT NULL CHECK (status IN ('pending', 'approved', 'rejected', 'withdrawn', 'sent')),
    created_at   timestamptz NOT NULL,
    decided_at   timestamptz,
    decided_by   uuid        REFERENCES users (id) ON DELETE SET NULL
);
CREATE UNIQUE INDEX collab_requests_pending ON collab_requests (igloo_id, user_id) WHERE status = 'pending';
CREATE INDEX collab_requests_people ON collab_requests (requester_id, user_id);

-- Who typed a command in a shared terminal; null is the igloo's owner.
ALTER TABLE command_events ADD COLUMN session_user_id uuid REFERENCES users (id) ON DELETE SET NULL;
CREATE INDEX command_events_session_user ON command_events (session_user_id, at DESC, id DESC) WHERE session_user_id IS NOT NULL;

-- One more view of a desktop that is open already: guacd's own id of the
-- connection to share, on its first view, and which view that is, on the others.
ALTER TABLE tunnels ADD COLUMN gateway_id text NOT NULL DEFAULT '', ADD COLUMN joined_id uuid;

CREATE TRIGGER change_collab_participants AFTER INSERT OR DELETE OR UPDATE OF role, ends_at, joined_at ON collab_participants
    FOR EACH ROW EXECUTE FUNCTION notify_change();
-- Support staff get an editor and a terminal of their own, which the agent
-- starts when it hears of them.
CREATE TRIGGER change_support_opened AFTER INSERT ON support_sessions
    FOR EACH ROW EXECUTE FUNCTION notify_change();

-- What ended an app session, as in 00701, and now also that the collaboration
-- session it came with is over.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION workspace_session_ended() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO workspace_session_ends (user_id, igloo_id, app, started_at, expires_at, client_ip, user_agent, reason)
    SELECT OLD.user_id, OLD.igloo_id, OLD.app, OLD.started_at, OLD.expires_at, OLD.client_ip, OLD.user_agent,
        CASE WHEN i.id IS NULL THEN 'deleted' WHEN i.status IN ('stopping', 'stopped', 'saved', 'archived', 'quarantined', 'deleting') THEN 'stopped'
            WHEN i.owner_id <> OLD.user_id AND NOT EXISTS (SELECT 1 FROM support_sessions s
                WHERE s.igloo_id = OLD.igloo_id AND s.user_id = OLD.user_id AND s.level = 'workspace' AND s.expires_at > now())
                AND NOT EXISTS (SELECT 1 FROM collab_participants p JOIN collab_sessions c ON c.id = p.session_id
                WHERE c.igloo_id = OLD.igloo_id AND p.user_id = OLD.user_id AND p.joined_at IS NOT NULL AND p.ends_at > now()) THEN 'access_ended' ELSE '' END
    FROM (SELECT) AS one LEFT JOIN igloos i ON i.id = OLD.igloo_id;
    RETURN NULL;
END $$;
-- +goose StatementEnd

CREATE OR REPLACE VIEW ticket_requests AS
SELECT 'access_request'::text AS kind, a.id, a.user_id AS requester_id, ARRAY[a.user_id]::uuid[] AS parties, ''::text AS igloo_name,
       jsonb_build_object('field', a.field, 'value', a.value, 'days', a.days)::jsonb AS detail, a.justification, ''::text AS source_name, ''::text AS classification,
       (a.status = 'pending')::boolean AS open, (a.status IN ('approved', 'denied'))::boolean AS settled, a.status AS outcome,
       coalesce((SELECT u.display_name FROM users u WHERE u.id = a.decided_by), '')::text AS decided_by, a.note, a.created_at
FROM access_requests a
UNION ALL
SELECT 'data_access_request', d.id, d.user_id, ARRAY[d.user_id], '',
       jsonb_build_object('mode', d.mode, 'days', d.days), d.justification, s.name, s.classification,
       d.status = 'pending', d.status IN ('approved', 'denied'), d.status,
       coalesce((SELECT string_agg(u.display_name, ', ' ORDER BY u.display_name) FROM users u WHERE u.id IN (d.owner_decided_by, d.manager_decided_by)), ''),
       d.note, d.created_at
FROM data_access_requests d JOIN data_sources s ON s.id = d.source_id
UNION ALL
SELECT 'download_request', r.id, r.requester_id, ARRAY[r.requester_id], r.igloo_name,
       jsonb_build_object('kind', r.kind, 'files', r.file_count, 'bytes', r.total_bytes, 'site', r.site_name), r.justification, '', '',
       r.status = 'pending', r.status IN ('approved', 'rejected') AND NOT r.auto_approved, r.status,
       coalesce((SELECT string_agg(u.display_name, ', ' ORDER BY x.decided_at) FROM download_decisions x JOIN users u ON u.id = x.approver_id WHERE x.request_id = r.id), ''),
       coalesce((SELECT string_agg(x.comment, ' ' ORDER BY x.decided_at) FROM download_decisions x WHERE x.request_id = r.id AND x.comment <> ''), ''), r.created_at
FROM download_requests r
UNION ALL
SELECT 'transfer', o.id, o.offered_by, ARRAY[o.offered_by, o.from_user_id], i.name,
       jsonb_build_object('from', f.display_name, 'to', t.display_name), o.message, '', '',
       o.status = 'open', o.status IN ('accepted', 'declined'), o.status,
       CASE WHEN o.status IN ('accepted', 'declined') THEN t.display_name ELSE '' END, o.problem, o.created_at
FROM transfer_offers o JOIN igloos i ON i.id = o.igloo_id JOIN users f ON f.id = o.from_user_id JOIN users t ON t.id = o.to_user_id
UNION ALL
SELECT 'change_request', c.id, c.author_id, ARRAY[c.author_id], '',
       jsonb_build_object('kind', c.kind, 'method', c.method, 'target', c.target_id, 'mode', c.mode,
                          'name', coalesce(c.after_json ->> 'name', c.before_json ->> 'name', c.body ->> 'name', '')), c.reason, '', '',
       c.status = 'pending', c.status IN ('applied', 'rejected') AND c.mode IN ('four_eyes', 'emergency'), c.status,
       coalesce((SELECT u.display_name FROM users u WHERE u.id = c.decided_by), ''), c.decision_comment, c.created_at
FROM change_requests c WHERE c.kind NOT IN ('ticket_integration', 'ticket_mapping')
UNION ALL
SELECT 'template_publish', p.id, p.requested_by, ARRAY[p.requested_by], p.igloo_name,
       jsonb_build_object('name', p.name, 'groups', (SELECT string_agg(g.name, ', ' ORDER BY g.name) FROM template_publish_groups x JOIN groups g ON g.id = x.group_id WHERE x.publish_id = p.id)),
       p.version_note, '', '',
       p.status = 'waiting', p.ended_at IS NOT NULL AND EXISTS (SELECT 1 FROM template_publish_groups x WHERE x.publish_id = p.id AND x.decision <> ''), p.status,
       coalesce((SELECT string_agg(DISTINCT u.display_name, ', ') FROM template_publish_groups x JOIN users u ON u.id = x.decided_by WHERE x.publish_id = p.id), ''),
       coalesce((SELECT string_agg(DISTINCT x.reason, ' ') FROM template_publish_groups x WHERE x.publish_id = p.id AND x.reason <> ''), p.detail), coalesce(p.scanned_at, p.created_at)
FROM template_publishes p WHERE p.status = 'waiting' OR p.ended_at IS NOT NULL
UNION ALL
SELECT 'barrier_crossing', b.id, b.user_id,
       ARRAY(SELECT u.id FROM users u WHERE u.id::text IN (b.user_id::text, b.counterpart_json ->> 'id', b.counterpart_json ->> 'owner')), '',
       jsonb_build_object('barrier', w.name, 'days', b.days), b.reason, '', '',
       b.status = 'pending', b.status IN ('approved', 'rejected'), b.status,
       coalesce((SELECT u.display_name FROM users u WHERE u.id = b.approved_by), ''), b.decision_note, b.created_at
FROM barrier_crossings b JOIN barriers w ON w.id = b.barrier_id
UNION ALL
SELECT 'problem_report', p.id, p.user_id, ARRAY[p.user_id], p.igloo_name, '{}'::jsonb, p.description, '', '',
       p.status = 'open', p.status = 'closed', p.status,
       coalesce((SELECT u.display_name FROM users u WHERE u.id = p.closed_by), ''), p.closed_note, p.sent_at
FROM problem_reports p WHERE p.status <> 'draft'
UNION ALL
SELECT 'collab_invite', q.id, q.requester_id, ARRAY[q.requester_id, q.user_id], i.name,
       jsonb_build_object('to', g.display_name, 'mode', q.role, 'minutes', q.minutes), q.reason, '', '',
       q.status = 'pending', q.status IN ('approved', 'rejected', 'sent'), q.status,
       coalesce((SELECT u.display_name FROM users u WHERE u.id = q.decided_by), ''), '', q.created_at
FROM collab_requests q JOIN igloos i ON i.id = q.igloo_id JOIN users g ON g.id = q.user_id;

-- +goose Down
DROP TRIGGER change_support_opened ON support_sessions;
CREATE OR REPLACE VIEW ticket_requests AS
SELECT 'access_request'::text AS kind, a.id, a.user_id AS requester_id, ARRAY[a.user_id]::uuid[] AS parties, ''::text AS igloo_name,
       jsonb_build_object('field', a.field, 'value', a.value, 'days', a.days)::jsonb AS detail, a.justification, ''::text AS source_name, ''::text AS classification,
       (a.status = 'pending')::boolean AS open, (a.status IN ('approved', 'denied'))::boolean AS settled, a.status AS outcome,
       coalesce((SELECT u.display_name FROM users u WHERE u.id = a.decided_by), '')::text AS decided_by, a.note, a.created_at
FROM access_requests a
UNION ALL
SELECT 'data_access_request', d.id, d.user_id, ARRAY[d.user_id], '',
       jsonb_build_object('mode', d.mode, 'days', d.days), d.justification, s.name, s.classification,
       d.status = 'pending', d.status IN ('approved', 'denied'), d.status,
       coalesce((SELECT string_agg(u.display_name, ', ' ORDER BY u.display_name) FROM users u WHERE u.id IN (d.owner_decided_by, d.manager_decided_by)), ''),
       d.note, d.created_at
FROM data_access_requests d JOIN data_sources s ON s.id = d.source_id
UNION ALL
SELECT 'download_request', r.id, r.requester_id, ARRAY[r.requester_id], r.igloo_name,
       jsonb_build_object('kind', r.kind, 'files', r.file_count, 'bytes', r.total_bytes, 'site', r.site_name), r.justification, '', '',
       r.status = 'pending', r.status IN ('approved', 'rejected') AND NOT r.auto_approved, r.status,
       coalesce((SELECT string_agg(u.display_name, ', ' ORDER BY x.decided_at) FROM download_decisions x JOIN users u ON u.id = x.approver_id WHERE x.request_id = r.id), ''),
       coalesce((SELECT string_agg(x.comment, ' ' ORDER BY x.decided_at) FROM download_decisions x WHERE x.request_id = r.id AND x.comment <> ''), ''), r.created_at
FROM download_requests r
UNION ALL
SELECT 'transfer', o.id, o.offered_by, ARRAY[o.offered_by, o.from_user_id], i.name,
       jsonb_build_object('from', f.display_name, 'to', t.display_name), o.message, '', '',
       o.status = 'open', o.status IN ('accepted', 'declined'), o.status,
       CASE WHEN o.status IN ('accepted', 'declined') THEN t.display_name ELSE '' END, o.problem, o.created_at
FROM transfer_offers o JOIN igloos i ON i.id = o.igloo_id JOIN users f ON f.id = o.from_user_id JOIN users t ON t.id = o.to_user_id
UNION ALL
SELECT 'change_request', c.id, c.author_id, ARRAY[c.author_id], '',
       jsonb_build_object('kind', c.kind, 'method', c.method, 'target', c.target_id, 'mode', c.mode,
                          'name', coalesce(c.after_json ->> 'name', c.before_json ->> 'name', c.body ->> 'name', '')), c.reason, '', '',
       c.status = 'pending', c.status IN ('applied', 'rejected') AND c.mode IN ('four_eyes', 'emergency'), c.status,
       coalesce((SELECT u.display_name FROM users u WHERE u.id = c.decided_by), ''), c.decision_comment, c.created_at
FROM change_requests c WHERE c.kind NOT IN ('ticket_integration', 'ticket_mapping')
UNION ALL
SELECT 'template_publish', p.id, p.requested_by, ARRAY[p.requested_by], p.igloo_name,
       jsonb_build_object('name', p.name, 'groups', (SELECT string_agg(g.name, ', ' ORDER BY g.name) FROM template_publish_groups x JOIN groups g ON g.id = x.group_id WHERE x.publish_id = p.id)),
       p.version_note, '', '',
       p.status = 'waiting', p.ended_at IS NOT NULL AND EXISTS (SELECT 1 FROM template_publish_groups x WHERE x.publish_id = p.id AND x.decision <> ''), p.status,
       coalesce((SELECT string_agg(DISTINCT u.display_name, ', ') FROM template_publish_groups x JOIN users u ON u.id = x.decided_by WHERE x.publish_id = p.id), ''),
       coalesce((SELECT string_agg(DISTINCT x.reason, ' ') FROM template_publish_groups x WHERE x.publish_id = p.id AND x.reason <> ''), p.detail), coalesce(p.scanned_at, p.created_at)
FROM template_publishes p WHERE p.status = 'waiting' OR p.ended_at IS NOT NULL
UNION ALL
SELECT 'barrier_crossing', b.id, b.user_id,
       ARRAY(SELECT u.id FROM users u WHERE u.id::text IN (b.user_id::text, b.counterpart_json ->> 'id', b.counterpart_json ->> 'owner')), '',
       jsonb_build_object('barrier', w.name, 'days', b.days), b.reason, '', '',
       b.status = 'pending', b.status IN ('approved', 'rejected'), b.status,
       coalesce((SELECT u.display_name FROM users u WHERE u.id = b.approved_by), ''), b.decision_note, b.created_at
FROM barrier_crossings b JOIN barriers w ON w.id = b.barrier_id
UNION ALL
SELECT 'problem_report', p.id, p.user_id, ARRAY[p.user_id], p.igloo_name, '{}'::jsonb, p.description, '', '',
       p.status = 'open', p.status = 'closed', p.status,
       coalesce((SELECT u.display_name FROM users u WHERE u.id = p.closed_by), ''), p.closed_note, p.sent_at
FROM problem_reports p WHERE p.status <> 'draft';
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION workspace_session_ended() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO workspace_session_ends (user_id, igloo_id, app, started_at, expires_at, client_ip, user_agent, reason)
    SELECT OLD.user_id, OLD.igloo_id, OLD.app, OLD.started_at, OLD.expires_at, OLD.client_ip, OLD.user_agent,
        CASE WHEN i.id IS NULL THEN 'deleted' WHEN i.status IN ('stopping', 'stopped', 'saved', 'archived', 'quarantined', 'deleting') THEN 'stopped'
            WHEN i.owner_id <> OLD.user_id AND NOT EXISTS (SELECT 1 FROM support_sessions s
                WHERE s.igloo_id = OLD.igloo_id AND s.user_id = OLD.user_id AND s.level = 'workspace' AND s.expires_at > now()) THEN 'support_ended' ELSE '' END
    FROM (SELECT) AS one LEFT JOIN igloos i ON i.id = OLD.igloo_id;
    RETURN NULL;
END $$;
-- +goose StatementEnd
ALTER TABLE tunnels DROP COLUMN gateway_id, DROP COLUMN joined_id;
ALTER TABLE command_events DROP COLUMN session_user_id;
DROP TABLE collab_requests;
DROP TABLE collab_participants;
DROP TABLE collab_sessions;
