-- +goose Up
-- Requests for data access and the grants an approval makes (spec §8.3,
-- §8.4). A request is routed to the source's owners, and to the requester's
-- manager when the rule asks for both; a grant lasts at most the rule's
-- max_grant_days. rule_ref names the policy rule the request was made under
-- (policy id, name, group, version), so a grant ends when no rule entitles
-- the person to ask for it any more; a standalone owner grant has none.
CREATE TABLE data_access_requests (
    id                 uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id            uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    source_id          uuid        NOT NULL REFERENCES data_sources (id) ON DELETE CASCADE,
    mode               text        NOT NULL CHECK (mode IN ('read', 'read_write')),
    auth_mode          text        NOT NULL,
    subpaths           text[]      NOT NULL DEFAULT '{}',
    justification      text        NOT NULL CHECK (length(btrim(justification)) BETWEEN 1 AND 1000),
    days               integer     NOT NULL CHECK (days BETWEEN 1 AND 365),
    igloo_ids          uuid[]      NOT NULL DEFAULT '{}',
    approval           text        NOT NULL CHECK (approval IN ('owner', 'owner_and_manager')),
    manager_id         uuid        REFERENCES users (id) ON DELETE SET NULL,
    rule_ref           jsonb       NOT NULL,
    status             text        NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'approved', 'denied', 'withdrawn')),
    owner_decided_by   uuid        REFERENCES users (id) ON DELETE SET NULL,
    manager_decided_by uuid        REFERENCES users (id) ON DELETE SET NULL,
    decided_at         timestamptz,
    note               text        NOT NULL DEFAULT '' CHECK (length(note) <= 500),
    created_at         timestamptz NOT NULL DEFAULT now(),
    CHECK ((status = 'pending') = (decided_at IS NULL)),
    CHECK (approval = 'owner' OR manager_id IS NOT NULL OR status <> 'pending')
);
-- One open request per person and source.
CREATE UNIQUE INDEX data_access_requests_open ON data_access_requests (user_id, source_id) WHERE status = 'pending';
CREATE INDEX data_access_requests_source ON data_access_requests (source_id) WHERE status = 'pending';

CREATE TABLE data_access_grants (
    id          uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id     uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    source_id   uuid        NOT NULL REFERENCES data_sources (id) ON DELETE CASCADE,
    mode        text        NOT NULL CHECK (mode IN ('read', 'read_write')),
    auth_mode   text        NOT NULL,
    subpaths    text[]      NOT NULL DEFAULT '{}',
    approved_by uuid[]      NOT NULL DEFAULT '{}',
    approved_at timestamptz NOT NULL DEFAULT now(),
    expires_at  timestamptz NOT NULL CHECK (expires_at > approved_at),
    request_id  uuid        UNIQUE REFERENCES data_access_requests (id) ON DELETE SET NULL,
    rule_ref    jsonb,
    revoked_at  timestamptz,
    revoked_by  uuid        REFERENCES users (id) ON DELETE SET NULL
);
CREATE INDEX data_access_grants_user ON data_access_grants (user_id, source_id) WHERE revoked_at IS NULL;

-- +goose Down
DROP TABLE data_access_grants;
DROP TABLE data_access_requests;
