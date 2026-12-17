-- +goose Up
-- People added to a group by hand (spec §5.1). Members who come through a
-- linked external group are not stored: they are read from external_groups,
-- which sign-in and the token refresh keep current.
CREATE TABLE group_members (
    group_id   uuid        NOT NULL REFERENCES groups (id) ON DELETE CASCADE,
    user_id    uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    -- NULL means until removed. A membership past its end no longer counts.
    expires_at timestamptz,
    added_by   uuid        REFERENCES users (id) ON DELETE SET NULL,
    added_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (group_id, user_id)
);
CREATE INDEX group_members_user ON group_members (user_id);

-- A group's links to Entra security groups and GitHub teams. Whoever holds
-- one of them, by an account that is switched on, is a member while they do.
CREATE TABLE group_external_links (
    group_id     uuid NOT NULL REFERENCES groups (id) ON DELETE CASCADE,
    provider     text NOT NULL CHECK (provider IN ('microsoft', 'github')),
    -- The provider's permanent id, as in external_groups.group_id: the Entra
    -- object id or the GitHub team id.
    group_ref    text NOT NULL,
    -- For display only.
    display_name text NOT NULL DEFAULT '',
    PRIMARY KEY (group_id, provider, group_ref)
);
CREATE INDEX group_external_links_ref ON group_external_links (provider, group_ref);

-- +goose Down
DROP TABLE group_external_links;
DROP TABLE group_members;
