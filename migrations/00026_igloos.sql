-- +goose Up
-- Igloos (spec §27, §12). Columns whose feature is not built yet keep a safe
-- empty default so later slices only start writing them.
CREATE TABLE igloos (
    id                     uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    -- The first 8 hex digits of id: the container tag iglu-<short_id>.
    short_id               text        GENERATED ALWAYS AS (substr(replace(id::text, '-', ''), 1, 8)) STORED UNIQUE,
    owner_id               uuid        NOT NULL REFERENCES users (id),
    name                   text        NOT NULL CHECK (name ~ '^[a-z0-9][a-z0-9-]{1,62}[a-z0-9]$'),
    description            text        NOT NULL DEFAULT '' CHECK (length(description) <= 500),
    kind                   text        NOT NULL DEFAULT 'normal' CHECK (kind IN ('normal', 'pr')),
    workspace_kind         text        NOT NULL DEFAULT 'lxc' CHECK (workspace_kind IN ('lxc', 'vm_linux', 'vm_windows')),
    node                   text        NOT NULL DEFAULT '',
    apps_json              jsonb       NOT NULL DEFAULT '[]',
    gpu_json               jsonb       NOT NULL DEFAULT '{}',
    pr_ref_json            jsonb       NOT NULL DEFAULT '{}',
    template_id            text        NOT NULL DEFAULT '',
    template_version       text        NOT NULL DEFAULT '',
    vmid                   integer     UNIQUE CHECK (vmid BETWEEN 100 AND 999999999),
    ip                     inet,
    mac                    macaddr,
    status                 text        NOT NULL DEFAULT 'queued' CHECK (status IN (
                               'queued', 'creating', 'starting', 'configuring', 'cloning', 'running',
                               'stopping', 'stopped', 'saving', 'saved', 'restoring', 'archived',
                               'quarantined', 'error', 'deleting')),
    -- When status last changed, to find igloos stuck in a transitional state.
    status_at              timestamptz NOT NULL DEFAULT now(),
    status_detail          text        NOT NULL DEFAULT '',
    error                  text        NOT NULL DEFAULT '',
    settings_json          jsonb       NOT NULL DEFAULT '{}',
    settings_hash          text        NOT NULL DEFAULT '',
    billing_group_id       uuid,
    agent_token_hash       bytea,
    agent_cert_fingerprint text        NOT NULL DEFAULT '',
    agent_version          text        NOT NULL DEFAULT '',
    repo_refs_json         jsonb       NOT NULL DEFAULT '[]',
    legal_hold             boolean     NOT NULL DEFAULT false,
    quarantine_json        jsonb       NOT NULL DEFAULT '{}',
    saved_at               timestamptz,
    archive_ref            text        NOT NULL DEFAULT '',
    created_at             timestamptz NOT NULL DEFAULT now(),
    last_active_at         timestamptz NOT NULL DEFAULT now(),
    expires_at             timestamptz
);
CREATE INDEX igloos_owner ON igloos (owner_id);
CREATE INDEX igloos_status ON igloos (status);

-- What happened to an igloo, for its event log.
CREATE TABLE igloo_events (
    id        bigserial   PRIMARY KEY,
    igloo_id  uuid        NOT NULL REFERENCES igloos (id) ON DELETE CASCADE,
    ts        timestamptz NOT NULL DEFAULT now(),
    kind      text        NOT NULL CHECK (kind ~ '^[a-z][a-z_]*(\.[a-z][a-z_]*)*$'),
    data_json jsonb       NOT NULL DEFAULT '{}'
);
CREATE INDEX igloo_events_igloo ON igloo_events (igloo_id, ts DESC);

-- Containers tagged iglu that no igloo owns (spec §12.1). Reported, never
-- deleted by Iglu.
CREATE TABLE igloo_orphans (
    vmid       integer     PRIMARY KEY,
    node       text        NOT NULL,
    name       text        NOT NULL DEFAULT '',
    tags       text        NOT NULL DEFAULT '',
    first_seen timestamptz NOT NULL DEFAULT now(),
    last_seen  timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE igloo_orphans;
DROP TABLE igloo_events;
DROP TABLE igloos;
