-- +goose Up
-- The groups each account holds at its provider: Entra security groups and
-- GitHub teams (spec §4). Replaced whole at every sign-in and token refresh,
-- and gone with the account. They feed group links (§5.1).
CREATE TABLE external_groups (
    provider text NOT NULL,
    subject  text NOT NULL,
    -- The provider's permanent id: the Entra object id or the GitHub team id.
    group_id text NOT NULL,
    -- For display only; empty when the provider gives ids alone.
    name     text NOT NULL,
    PRIMARY KEY (provider, subject, group_id),
    FOREIGN KEY (provider, subject) REFERENCES identities (provider, subject) ON DELETE CASCADE
);
-- Group links ask "who holds this group?".
CREATE INDEX external_groups_group ON external_groups (provider, group_id);

-- +goose Down
DROP TABLE external_groups;
