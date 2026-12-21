-- +goose Up
-- Information barriers (spec §5.9): two sides of groups kept apart, the
-- time-boxed crossings compliance approves, and the attempts barriers stop.
CREATE TABLE barriers (
    id          uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    name        text        NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    description text        NOT NULL DEFAULT '' CHECK (length(description) <= 500),
    -- block denies outright; crossing_required denies without an active crossing.
    mode        text        NOT NULL CHECK (mode IN ('block', 'crossing_required')),
    owner_id    uuid        REFERENCES users (id) ON DELETE SET NULL,
    enabled     boolean     NOT NULL DEFAULT true,
    version     integer     NOT NULL DEFAULT 1,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX barriers_name ON barriers (lower(name));

-- The groups on each side. A row, not an array, so a group a barrier names
-- cannot be deleted from under it.
CREATE TABLE barrier_sides (
    barrier_id uuid NOT NULL REFERENCES barriers (id) ON DELETE CASCADE,
    side       text NOT NULL CHECK (side IN ('a', 'b')),
    group_id   uuid NOT NULL REFERENCES groups (id) ON DELETE RESTRICT,
    PRIMARY KEY (barrier_id, group_id)
);
CREATE INDEX barrier_sides_group ON barrier_sides (group_id);

CREATE TABLE barrier_crossings (
    id              uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    barrier_id      uuid        NOT NULL REFERENCES barriers (id) ON DELETE CASCADE,
    user_id         uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    -- {"type":"user","id":...} or {"type":"resource","kind":...,"id":...}
    counterpart_json jsonb      NOT NULL,
    reason          text        NOT NULL CHECK (length(reason) BETWEEN 1 AND 1000),
    status          text        NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'approved', 'rejected', 'revoked')),
    days            integer     NOT NULL CHECK (days BETWEEN 1 AND 30),
    created_at      timestamptz NOT NULL DEFAULT now(),
    approved_by     uuid        REFERENCES users (id) ON DELETE SET NULL,
    decided_at      timestamptz,
    decision_note   text        NOT NULL DEFAULT '' CHECK (length(decision_note) <= 1000),
    expires_at      timestamptz
);
CREATE INDEX barrier_crossings_user ON barrier_crossings (user_id, status);

-- Each attempt a barrier stopped, kept for the page's last 30 days and the
-- anomaly rule (more than 3 in a day alerts compliance).
CREATE TABLE barrier_events (
    id         bigserial   PRIMARY KEY,
    barrier_id uuid        REFERENCES barriers (id) ON DELETE SET NULL,
    actor_id   uuid        REFERENCES users (id) ON DELETE SET NULL,
    other_id   uuid        REFERENCES users (id) ON DELETE SET NULL,
    purpose    text        NOT NULL CHECK (length(purpose) BETWEEN 1 AND 100),
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX barrier_events_actor ON barrier_events (actor_id, created_at);
CREATE INDEX barrier_events_at ON barrier_events (created_at);

-- +goose Down
DROP TABLE barrier_events;
DROP TABLE barrier_crossings;
DROP TABLE barrier_sides;
DROP TABLE barriers;
