-- +goose Up
-- The ticket of each request (spec §13.5). A row starts as a ticket still to
-- be made and is over once done_at is set.
CREATE TABLE ticket_links (
    id            uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    -- What it is about: a kind of ticket_mappings, and the request's id.
    object_type   text        NOT NULL,
    object_id     uuid        NOT NULL,
    connection_id text        NOT NULL REFERENCES ticket_integrations (id),
    provider      text        NOT NULL,
    -- The table or the project it was made in, what the tool calls it, what
    -- people call it, and where they open it. Empty until it is made.
    target        text        NOT NULL DEFAULT '',
    ticket_id     text        NOT NULL DEFAULT '',
    number        text        NOT NULL DEFAULT '',
    url           text        NOT NULL DEFAULT '',
    -- Its state when Iglu last looked.
    state         text        NOT NULL DEFAULT '',
    synced_at     timestamptz,
    -- What it still needs: the diagnostics of a problem report, and a comment.
    attached      boolean     NOT NULL DEFAULT false,
    comment       text        NOT NULL DEFAULT '',
    -- Its request is over and the outcome is in the comment: what is left is
    -- to close it.
    closing       boolean     NOT NULL DEFAULT false,
    -- The decision Iglu took from it, and who made it: a person in Iglu, or
    -- the name in the ticketing tool of someone Iglu does not know.
    decision      text        NOT NULL DEFAULT '' CHECK (decision IN ('', 'approved', 'rejected')),
    decider_id    uuid        REFERENCES users (id) ON DELETE SET NULL,
    decided_by    text        NOT NULL DEFAULT '',
    -- A decision Iglu would not take, so that it is refused once, and why.
    refused       text        NOT NULL DEFAULT '',
    problem       text        NOT NULL DEFAULT '',
    -- The retry queue.
    tries         integer     NOT NULL DEFAULT 0,
    next_at       timestamptz NOT NULL DEFAULT now(),
    last_error    text        NOT NULL DEFAULT '',
    created_at    timestamptz NOT NULL DEFAULT now(),
    done_at       timestamptz,
    UNIQUE (object_type, object_id)
);
CREATE INDEX ticket_links_due ON ticket_links (connection_id, next_at) WHERE done_at IS NULL;
CREATE INDEX ticket_links_decider ON ticket_links (decider_id) WHERE decider_id IS NOT NULL;
CREATE INDEX ticket_links_ticket ON ticket_links (connection_id, ticket_id) WHERE done_at IS NULL;

-- Every request that can have a ticket, whatever its kind. A new kind joins
-- with CREATE OR REPLACE VIEW, one more part and an entry in ticketing.Kinds.
-- settled says that someone decided it; parties are those who may not.
-- Changes to ticketing itself are left out, so that a broken tool cannot keep
-- Iglu from being set right (D-715).
CREATE VIEW ticket_requests AS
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

-- +goose Down
DROP VIEW ticket_requests;
DROP TABLE ticket_links;
