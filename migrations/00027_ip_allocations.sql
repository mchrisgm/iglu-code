-- +goose Up
-- Static igloo addresses (spec §7.1). An address is active until released,
-- then cools down for 10 minutes before it is given out again. The partial
-- unique index means two igloos can never hold the same active address.
CREATE TABLE ip_allocations (
    id           bigserial   PRIMARY KEY,
    ip           inet        NOT NULL,
    igloo_id     uuid        REFERENCES igloos (id) ON DELETE SET NULL,
    allocated_at timestamptz NOT NULL DEFAULT now(),
    released_at  timestamptz
);
CREATE UNIQUE INDEX ip_allocations_active ON ip_allocations (ip) WHERE released_at IS NULL;
CREATE INDEX ip_allocations_igloo ON ip_allocations (igloo_id) WHERE released_at IS NULL;
CREATE UNIQUE INDEX igloos_mac ON igloos (mac);

-- +goose Down
DROP INDEX igloos_mac;
DROP TABLE ip_allocations;
