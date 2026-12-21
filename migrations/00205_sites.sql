-- +goose Up
-- Hosted sites (spec §24): a name on the web zone for a port, a folder or a
-- published snapshot of one igloo. A site has no permissions of its own:
-- exposure and audience are capped by the igloo's settings and its owner's
-- entitlements whenever they are read.
CREATE TABLE sites (
    id              uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    igloo_id        uuid        NOT NULL REFERENCES igloos (id) ON DELETE CASCADE,
    owner_id        uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name            text        NOT NULL CHECK (name ~ '^[a-z0-9][a-z0-9-]{1,38}[a-z0-9]$'),
    type            text        NOT NULL CHECK (type IN ('live_port', 'static_live', 'static_snapshot')),
    -- live_port: the app's port; the relay or static port is Iglu's own.
    port            integer     CHECK (port BETWEEN 1 AND 65535),
    folder          text,
    relay_port      integer     CHECK (relay_port BETWEEN 40000 AND 40999),
    static_port     integer     CHECK (static_port BETWEEN 41000 AND 41999),
    -- A managed process: {"argv": [...], "workdir": "...", "env": {...}}.
    process_json    jsonb,
    exposure        text        NOT NULL DEFAULT 'private' CHECK (exposure IN ('private', 'iglu_users', 'firm')),
    -- iglu_users: {"users": [ids], "groups": [ids]}.
    audience_json   jsonb       NOT NULL DEFAULT '{"users": [], "groups": []}',
    expires_at      timestamptz,
    keep_awake      boolean     NOT NULL DEFAULT false,
    wake_on_request boolean     NOT NULL DEFAULT false,
    health_path     text        NOT NULL DEFAULT '/' CHECK (health_path LIKE '/%'),
    pass_identity   boolean     NOT NULL DEFAULT false,
    allow_embed     boolean     NOT NULL DEFAULT false,
    -- Static types: sources added to the strict CSP, within hosting.static_csp_sources.
    csp_sources     jsonb       NOT NULL DEFAULT '[]',
    state           text        NOT NULL DEFAULT 'starting'
        CHECK (state IN ('live', 'starting', 'down', 'asleep', 'waking', 'paused', 'expired', 'revoked', 'suspended')),
    state_reason    text        NOT NULL DEFAULT '',
    health_failures integer     NOT NULL DEFAULT 0,
    live_version    integer,
    warned_at       timestamptz,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    -- Set when the site is revoked or expires; its name then goes on cooldown.
    ended_at        timestamptz,
    CHECK (type <> 'live_port' OR port IS NOT NULL),
    CHECK (type = 'live_port' OR folder IS NOT NULL)
);
CREATE UNIQUE INDEX sites_name ON sites (name) WHERE ended_at IS NULL;
CREATE UNIQUE INDEX sites_relay_port ON sites (igloo_id, relay_port) WHERE ended_at IS NULL;
CREATE UNIQUE INDEX sites_static_port ON sites (igloo_id, static_port) WHERE ended_at IS NULL;
CREATE INDEX sites_igloo ON sites (igloo_id) WHERE ended_at IS NULL;
CREATE INDEX sites_owner ON sites (owner_id) WHERE ended_at IS NULL;

-- Names not free to take (spec §24.4): reserved by an admin (for everyone,
-- or for one group), an old name redirecting to its renamed site for 30 days,
-- or a deleted site's name on cooldown.
CREATE TABLE site_names (
    name        text        PRIMARY KEY CHECK (name ~ '^[a-z0-9][a-z0-9-]{1,38}[a-z0-9]$'),
    kind        text        NOT NULL CHECK (kind IN ('reserved', 'redirect', 'cooldown')),
    site_id     uuid        REFERENCES sites (id) ON DELETE CASCADE,
    owner_group uuid        REFERENCES groups (id) ON DELETE CASCADE,
    reason      text        NOT NULL DEFAULT '',
    created_by  uuid        REFERENCES users (id) ON DELETE SET NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    until       timestamptz,
    CHECK (kind <> 'redirect' OR site_id IS NOT NULL),
    CHECK (kind = 'reserved' OR until IS NOT NULL)
);

-- The ticket handshake between the main origin and a site's host (spec
-- §24.6), as for workspaces: one-time, 30 seconds, tied to the browser.
CREATE TABLE site_tickets (
    hash         bytea       PRIMARY KEY,
    site_id      uuid        NOT NULL REFERENCES sites (id) ON DELETE CASCADE,
    user_id      uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    session_hash bytea       NOT NULL REFERENCES sessions (id_hash) ON DELETE CASCADE,
    agent_hash   bytea       NOT NULL,
    inspect      text,       -- Inspect as admin: the reason given
    next         text        NOT NULL DEFAULT '/',
    expires_at   timestamptz NOT NULL
);

-- What __Host-iglu-site stands for: 8 hours at most, while the main session lasts.
CREATE TABLE site_sessions (
    hash         bytea       PRIMARY KEY,
    site_id      uuid        NOT NULL REFERENCES sites (id) ON DELETE CASCADE,
    user_id      uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    session_hash bytea       NOT NULL REFERENCES sessions (id_hash) ON DELETE CASCADE,
    inspect      boolean     NOT NULL DEFAULT false,
    expires_at   timestamptz NOT NULL
);
CREATE INDEX site_sessions_expires_at ON site_sessions (expires_at);

-- Who opened a site (the owner's site page and the daily summary).
CREATE TABLE site_viewers (
    site_id    uuid        NOT NULL REFERENCES sites (id) ON DELETE CASCADE,
    user_id    uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    first_seen timestamptz NOT NULL,
    last_seen  timestamptz NOT NULL,
    requests   bigint      NOT NULL DEFAULT 0,
    -- Requests not yet in a daily access summary.
    unsummed   bigint      NOT NULL DEFAULT 0,
    PRIMARY KEY (site_id, user_id)
);

-- Requests and errors per hour, for the 24-hour sparklines.
CREATE TABLE site_request_hours (
    site_id  uuid        NOT NULL REFERENCES sites (id) ON DELETE CASCADE,
    hour     timestamptz NOT NULL,
    requests bigint      NOT NULL DEFAULT 0,
    errors   bigint      NOT NULL DEFAULT 0,
    PRIMARY KEY (site_id, hour)
);

-- Published snapshots (spec §24.2): immutable versions, kept encrypted on
-- the Iglu host and served by the edge.
CREATE TABLE site_versions (
    site_id    uuid        NOT NULL REFERENCES sites (id) ON DELETE CASCADE,
    number     integer     NOT NULL,
    files      integer     NOT NULL,
    bytes      bigint      NOT NULL,
    -- [{"path": "...", "size": n, "sha256": "..."}], for the diff summary.
    manifest   jsonb       NOT NULL,
    created_by uuid        REFERENCES users (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (site_id, number)
);

-- +goose Down
DROP TABLE site_versions;
DROP TABLE site_request_hours;
DROP TABLE site_viewers;
DROP TABLE site_sessions;
DROP TABLE site_tickets;
DROP TABLE site_names;
DROP TABLE sites;
