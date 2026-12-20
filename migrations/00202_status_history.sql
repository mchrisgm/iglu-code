-- +goose Up
-- Incidents and scheduled maintenance posted on the status page, their
-- updates, and each component's minutes per day for 90 days of history with
-- uptime (spec §19.6). Everything here is shown to whoever sees the page.
CREATE TABLE status_incidents (
    id          uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    kind        text        NOT NULL CHECK (kind IN ('incident', 'maintenance')),
    title       text        NOT NULL,
    body        text        NOT NULL DEFAULT '',
    components  text[]      NOT NULL DEFAULT '{}',
    -- impact is what an open incident does to its components.
    impact      text        NOT NULL DEFAULT 'degraded' CHECK (impact IN ('degraded', 'outage', 'maintenance')),
    starts_at   timestamptz NOT NULL,
    ends_at     timestamptz,
    resolved_at timestamptz,
    created_by  uuid        REFERENCES users (id) ON DELETE SET NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    version     integer     NOT NULL DEFAULT 1,
    CHECK (ends_at IS NULL OR ends_at > starts_at)
);
CREATE INDEX status_incidents_starts ON status_incidents (starts_at DESC);

CREATE TABLE status_incident_updates (
    id          bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    incident_id uuid        NOT NULL REFERENCES status_incidents (id) ON DELETE CASCADE,
    body        text        NOT NULL,
    created_by  uuid        REFERENCES users (id) ON DELETE SET NULL,
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX status_incident_updates_incident ON status_incident_updates (incident_id, created_at);

-- One row per component and day (UTC): the minutes Iglu measured it, and how
-- many of them were degraded, out or under maintenance.
CREATE TABLE status_days (
    day          date    NOT NULL,
    component    text    NOT NULL,
    name         text    NOT NULL,
    minutes      integer NOT NULL DEFAULT 0,
    degraded     integer NOT NULL DEFAULT 0,
    outage       integer NOT NULL DEFAULT 0,
    maintenance  integer NOT NULL DEFAULT 0,
    PRIMARY KEY (day, component)
);

-- +goose Down
DROP TABLE status_days;
DROP TABLE status_incident_updates;
DROP TABLE status_incidents;
