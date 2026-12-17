-- +goose Up
-- Who holds which role, and for which part of the organisation (spec §4.1).
CREATE TABLE role_assignments (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    -- A role that is assigned cannot be deleted from under its holders.
    role_id        uuid NOT NULL REFERENCES roles (id) ON DELETE RESTRICT,
    principal_type text NOT NULL CHECK (principal_type IN ('user', 'iglu_group', 'entra_group')),
    -- The user id, the Iglu group id, or the Entra group's object id.
    principal_id   text NOT NULL,
    -- {"type":"global"}, {"type":"groups","group_ids":[…],"include_descendants":true}
    -- or {"type":"cost_centres","values":[…]}.
    scope_json     jsonb NOT NULL DEFAULT '{"type":"global"}' CHECK (jsonb_typeof(scope_json) = 'object'),
    -- An eligible assignment counts only while its holder has activated it.
    eligible       boolean NOT NULL DEFAULT false,
    max_activation_hours integer NOT NULL DEFAULT 4 CHECK (max_activation_hours > 0),
    expires_at     timestamptz,
    reason         text NOT NULL DEFAULT '',
    created_by     uuid REFERENCES users (id) ON DELETE SET NULL,
    -- Becomes a foreign key to change_requests with change approval (§13.1).
    change_request_id uuid,
    created_at     timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX role_assignments_principal ON role_assignments (principal_type, principal_id);
CREATE INDEX role_assignments_role ON role_assignments (role_id);

-- +goose Down
DROP TABLE role_assignments;
