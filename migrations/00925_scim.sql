-- +goose Up
-- The directory the firm's identity provider pushes over SCIM (extension spec
-- §36): people, their groups, and the tokens it is let in with. It belongs to
-- the OIDC provider that is set, and goes when another one is.

-- Where the groups of an OIDC account come from: its token (claim), this
-- directory (scim) or nowhere (none). The setting has a row only once somebody
-- changed it.
CREATE FUNCTION oidc_groups_source() RETURNS text
LANGUAGE sql STABLE AS $$
    SELECT COALESCE((SELECT value_json #>> '{}' FROM settings WHERE key = 'identity.oidc_groups_source'), 'claim')
$$;

-- Whether this directory counts: identity.scim_enabled, off until somebody
-- turned it on.
CREATE FUNCTION scim_on() RETURNS boolean
LANGUAGE sql STABLE AS $$
    SELECT COALESCE((SELECT value_json = 'true' FROM settings WHERE key = 'identity.scim_enabled'), false)
$$;

-- A token opens /scim/v2 while the provider it was made for is the one set.
-- Only its SHA-256 is stored. Revoked ones stay for the time of last use.
CREATE TABLE scim_tokens (
    id           uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    hash         bytea       NOT NULL UNIQUE CHECK (length(hash) = 32),
    issuer       text        NOT NULL,
    label        text        NOT NULL,
    -- The networks it may come from; empty means any.
    addresses    text[]      NOT NULL DEFAULT '{}',
    created_by   uuid        REFERENCES users (id) ON DELETE SET NULL,
    created_at   timestamptz NOT NULL,
    expires_at   timestamptz NOT NULL,
    last_used_at timestamptz,
    revoked_at   timestamptz
);

-- One record of the provider for one person. An empty text is one it did not
-- send. A record it deleted keeps its id, and the account it belonged to, for
-- identity.scim_deleted_record_days.
CREATE TABLE scim_people (
    id           uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    -- identities.subject of the OIDC account it is bound to, for good: it
    -- outlives the account, so it is no foreign key.
    subject      text        UNIQUE,
    external_id  text        NOT NULL DEFAULT '',
    user_name    text        NOT NULL,
    display_name text        NOT NULL DEFAULT '',
    given_name   text        NOT NULL DEFAULT '',
    family_name  text        NOT NULL DEFAULT '',
    email        text        NOT NULL DEFAULT '',
    job_title    text        NOT NULL DEFAULT '',
    user_type    text        NOT NULL DEFAULT '',
    department   text        NOT NULL DEFAULT '',
    cost_centre  text        NOT NULL DEFAULT '',
    -- What the provider calls the manager: the id of their record, if it
    -- follows the standard.
    manager      text        NOT NULL DEFAULT '',
    active       boolean     NOT NULL DEFAULT true,
    created_at   timestamptz NOT NULL,
    changed_at   timestamptz NOT NULL,
    deleted_at   timestamptz
);
CREATE UNIQUE INDEX scim_people_user_name ON scim_people (lower(user_name)) WHERE deleted_at IS NULL;
CREATE UNIQUE INDEX scim_people_external_id ON scim_people (external_id) WHERE deleted_at IS NULL AND external_id <> '';

-- Two groups may have one name: Iglu goes by the id.
CREATE TABLE scim_groups (
    id           uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    external_id  text        NOT NULL DEFAULT '',
    display_name text        NOT NULL,
    created_at   timestamptz NOT NULL,
    changed_at   timestamptz NOT NULL
);

CREATE TABLE scim_group_members (
    group_id  uuid NOT NULL REFERENCES scim_groups (id) ON DELETE CASCADE,
    person_id uuid NOT NULL REFERENCES scim_people (id) ON DELETE CASCADE,
    PRIMARY KEY (group_id, person_id)
);
CREATE INDEX scim_group_members_person ON scim_group_members (person_id);

-- What the provider was refused lately, in Iglu's words; the same again counts
-- up. Only the newest few stay.
CREATE TABLE scim_errors (
    what    text        PRIMARY KEY,
    times   bigint      NOT NULL DEFAULT 1,
    last_at timestamptz NOT NULL
);

-- The rows external_groups must have while groups come from this directory:
-- those of the accounts in use whose record is active.
CREATE VIEW scim_account_groups AS
SELECT p.id AS person_id, p.subject, g.id::text AS group_id, g.display_name AS name
FROM scim_people p
JOIN identities i ON i.provider = 'oidc' AND i.subject = p.subject AND i.status = 'active'
JOIN scim_group_members m ON m.person_id = p.id
JOIN scim_groups g ON g.id = m.group_id
WHERE p.active AND p.deleted_at IS NULL;

-- +goose Down
DROP VIEW scim_account_groups;
DROP TABLE scim_errors;
DROP TABLE scim_group_members;
DROP TABLE scim_groups;
DROP TABLE scim_people;
DROP TABLE scim_tokens;
DROP FUNCTION scim_on();
DROP FUNCTION oidc_groups_source();
