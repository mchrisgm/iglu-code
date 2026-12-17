-- +goose Up
-- When someone switched an eligible role on, and until when (spec §4.1).
-- A row whose expires_at has passed is history; nothing has to remove it.
CREATE TABLE role_activations (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    assignment_id uuid NOT NULL REFERENCES role_assignments (id) ON DELETE CASCADE,
    -- For a group's assignment each member activates for themselves.
    user_id       uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    reason        text NOT NULL CHECK (reason <> ''),
    activated_at  timestamptz NOT NULL,
    expires_at    timestamptz NOT NULL,
    CHECK (expires_at > activated_at)
);
CREATE INDEX role_activations_holder ON role_activations (assignment_id, user_id, expires_at);

-- +goose Down
DROP TABLE role_activations;
