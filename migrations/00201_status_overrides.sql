-- +goose Up
-- Admins' states for components of the status page (spec §19.6, permission
-- status.manage). The message is shown to anyone who can see the page.
CREATE TABLE status_overrides (
    component  text        PRIMARY KEY,
    state      text        NOT NULL CHECK (state IN ('operational', 'degraded', 'outage', 'maintenance')),
    message    text        NOT NULL DEFAULT '',
    expires_at timestamptz,
    set_by     uuid        REFERENCES users (id) ON DELETE SET NULL,
    set_at     timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE status_overrides;
