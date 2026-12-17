-- +goose Up
-- Roles group permissions and inherit from each other (spec §4.1). The
-- permissions themselves are a catalogue in code, not a table. Built-in roles
-- are written here from code at every start.
CREATE TABLE roles (
    id               uuid    PRIMARY KEY DEFAULT gen_random_uuid(),
    name             text    NOT NULL UNIQUE,
    description      text    NOT NULL DEFAULT '',
    -- The role's own permissions, as a JSON array of catalogue names.
    permissions_json jsonb   NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(permissions_json) = 'array'),
    is_builtin       boolean NOT NULL DEFAULT false,
    -- Goes up by one with every change.
    version          integer NOT NULL DEFAULT 1
);

-- A role holds everything its parents hold. A role that others inherit from
-- cannot be deleted from under them.
CREATE TABLE role_parents (
    role_id        uuid NOT NULL REFERENCES roles (id) ON DELETE CASCADE,
    parent_role_id uuid NOT NULL REFERENCES roles (id) ON DELETE RESTRICT,
    PRIMARY KEY (role_id, parent_role_id),
    CONSTRAINT role_parents_not_self CHECK (role_id <> parent_role_id)
);
CREATE INDEX role_parents_parent ON role_parents (parent_role_id);

-- +goose Down
DROP TABLE role_parents;
DROP TABLE roles;
