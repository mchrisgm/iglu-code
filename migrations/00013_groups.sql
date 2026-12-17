-- +goose Up
-- Iglu's own groups (spec §5.1). Policies and role assignments made to a
-- group reach its members and the members of every group nested below it.
-- Members, external links and policies get their tables with those features.
CREATE TABLE groups (
    id          uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    name        text        NOT NULL,
    description text        NOT NULL DEFAULT '',
    -- Built-in groups (Everyone) are written from code and cannot be changed.
    is_builtin  boolean     NOT NULL DEFAULT false,
    -- Empty when the group has none (spec §14).
    cost_centre text        NOT NULL DEFAULT '',
    -- Goes up by one with every change.
    version     integer     NOT NULL DEFAULT 1,
    created_at  timestamptz NOT NULL DEFAULT now()
);
-- Two groups whose names differ only in case would be told apart by nobody.
CREATE UNIQUE INDEX groups_name ON groups (lower(name));

-- Every group that is not built in has at least one owner (checked in code).
-- An owner cannot be deleted from under their group: move the group first.
CREATE TABLE group_owners (
    group_id uuid NOT NULL REFERENCES groups (id) ON DELETE CASCADE,
    user_id  uuid NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
    PRIMARY KEY (group_id, user_id)
);
CREATE INDEX group_owners_user ON group_owners (user_id);

-- Nesting: members of a group count as members of each of its parents. Code
-- keeps this free of cycles and at most five groups deep. A group with groups
-- below it cannot be deleted from over them.
CREATE TABLE group_parents (
    group_id        uuid NOT NULL REFERENCES groups (id) ON DELETE CASCADE,
    parent_group_id uuid NOT NULL REFERENCES groups (id) ON DELETE RESTRICT,
    PRIMARY KEY (group_id, parent_group_id),
    CONSTRAINT group_parents_not_self CHECK (group_id <> parent_group_id)
);
CREATE INDEX group_parents_parent ON group_parents (parent_group_id);

-- +goose Down
DROP TABLE group_parents;
DROP TABLE group_owners;
DROP TABLE groups;
