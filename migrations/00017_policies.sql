-- +goose Up
-- Policies (spec §5.1): named, versioned bundles of policy-field values that
-- grant (add) or restrict (cap). Their values are checked against the
-- settings registry in code; keys are registry keys.
CREATE TABLE policies (
    id          uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    name        text        NOT NULL,
    description text        NOT NULL DEFAULT '',
    kind        text        NOT NULL CHECK (kind IN ('grant', 'restrict')),
    -- Field key → value, only the fields the policy sets.
    fields      jsonb       NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(fields) = 'object'),
    -- Built-in policies (no-access) are written from code and cannot be changed.
    is_builtin  boolean     NOT NULL DEFAULT false,
    -- Goes up by one with every change; the explanation map names it (§13.2).
    version     integer     NOT NULL DEFAULT 1,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX policies_name ON policies (lower(name));

-- The policies attached to a group reach its members and the members of
-- every group below it. A policy attached somewhere cannot be deleted.
CREATE TABLE group_policies (
    group_id  uuid NOT NULL REFERENCES groups (id) ON DELETE CASCADE,
    policy_id uuid NOT NULL REFERENCES policies (id) ON DELETE RESTRICT,
    PRIMARY KEY (group_id, policy_id)
);
CREATE INDEX group_policies_policy ON group_policies (policy_id);

-- +goose Down
DROP TABLE group_policies;
DROP TABLE policies;
