-- +goose Up
-- What an information barrier keeps from people who had it before (spec
-- §5.9): the report for compliance and the notices to owners. The barrier
-- itself is checked wherever these are opened, so nothing reads this table
-- to refuse anyone, and a row goes once nothing of it crosses. No foreign
-- keys to users: the scan rebuilds the lists.
CREATE TABLE barrier_suspensions (
    barrier_id uuid        NOT NULL REFERENCES barriers (id) ON DELETE CASCADE,
    kind       text        NOT NULL CHECK (kind IN ('site', 'project', 'data_source')),
    object_id  uuid        NOT NULL,
    name       text        NOT NULL,
    owners     uuid[]      NOT NULL,
    people     uuid[]      NOT NULL CHECK (cardinality(people) > 0),
    found_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (barrier_id, kind, object_id)
);

-- +goose Down
DROP TABLE barrier_suspensions;
