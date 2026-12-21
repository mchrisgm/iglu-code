-- +goose Up
-- People set up before their first sign-in (spec §4.2), keyed on their
-- email address and claimed by the strong checks in internal/pending.
CREATE TABLE pending_users (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    email_normalised text        NOT NULL CHECK (email_normalised = lower(email_normalised) AND email_normalised LIKE '%_@_%' AND length(email_normalised) <= 254),
    -- The Entra object ID once the directory lookup found the person.
    resolved_oid     text        CHECK (resolved_oid <> ''),
    github_login     text        CHECK (github_login ~ '^[a-z0-9]([a-z0-9-]{0,37}[a-z0-9])?$'),
    display_name     text        NOT NULL DEFAULT '' CHECK (length(display_name) <= 200),
    department       text        NOT NULL DEFAULT '' CHECK (length(department) <= 200),
    persona          text        CHECK (persona IN ('developer', 'analyst', 'other')),
    welcome_note     text        NOT NULL DEFAULT '' CHECK (length(welcome_note) <= 1000),
    note             text        NOT NULL DEFAULT '' CHECK (length(note) <= 500),
    active_from      date,
    expires_at       timestamptz,
    invited_by       uuid        REFERENCES users (id) ON DELETE SET NULL,
    status           text        NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'claimed', 'expired', 'revoked')),
    claimed_user_id  uuid        REFERENCES users (id) ON DELETE SET NULL,
    claimed_at       timestamptz,
    -- When the groups and roles became the user's: at the claim, or on
    -- active_from for someone who signed in before their start date.
    applied_at       timestamptz,
    -- When the user was suspended because this invitation's access ended
    -- and nothing else gave them any: once, so an admin can lift it.
    lapsed_at        timestamptz,
    match_method     text        CHECK (match_method IN ('oid', 'email', 'github_login', 'github_email')),
    -- found, not_found or failed; NULL before the first lookup.
    lookup_result    text        CHECK (lookup_result IN ('found', 'not_found', 'failed')),
    last_lookup_at   timestamptz,
    version          integer     NOT NULL DEFAULT 1,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now()
);
-- One open record per email, directory account and GitHub login, so a
-- sign-in never has two records to choose from.
CREATE UNIQUE INDEX pending_users_email ON pending_users (email_normalised) WHERE status = 'pending';
CREATE UNIQUE INDEX pending_users_oid ON pending_users (resolved_oid) WHERE status = 'pending';
CREATE UNIQUE INDEX pending_users_github ON pending_users (github_login) WHERE status = 'pending';

CREATE TABLE pending_memberships (
    pending_user_id uuid NOT NULL REFERENCES pending_users (id) ON DELETE CASCADE,
    group_id        uuid NOT NULL REFERENCES groups (id) ON DELETE CASCADE,
    expires_at      timestamptz,
    PRIMARY KEY (pending_user_id, group_id)
);
CREATE INDEX pending_memberships_group ON pending_memberships (group_id);

CREATE TABLE pending_role_assignments (
    id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    pending_user_id   uuid  NOT NULL REFERENCES pending_users (id) ON DELETE CASCADE,
    role_id           uuid  NOT NULL REFERENCES roles (id) ON DELETE CASCADE,
    -- An invitation that gives roles goes through change approval itself,
    -- so its roles are assigned at the claim (D-458).
    scope_json        jsonb NOT NULL DEFAULT '{"type":"global"}' CHECK (jsonb_typeof(scope_json) = 'object')
);
CREATE INDEX pending_role_assignments_user ON pending_role_assignments (pending_user_id);

-- +goose Down
DROP TABLE pending_role_assignments;
DROP TABLE pending_memberships;
DROP TABLE pending_users;
