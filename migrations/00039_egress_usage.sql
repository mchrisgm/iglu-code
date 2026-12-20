-- +goose Up
-- Allowed egress per igloo, host and minute (spec §7.5), with bytes each way,
-- for metering (§14) and anomaly detection (§17). No foreign keys: the
-- history outlives the igloo and its owner's account.
CREATE TABLE egress_usage (
    igloo_id    uuid        NOT NULL,
    user_id     uuid        NOT NULL,
    host        text        NOT NULL,
    minute      timestamptz NOT NULL,
    connections bigint      NOT NULL DEFAULT 0,
    bytes_up    bigint      NOT NULL DEFAULT 0,
    bytes_down  bigint      NOT NULL DEFAULT 0,
    PRIMARY KEY (igloo_id, host, minute)
);
CREATE INDEX egress_usage_minute ON egress_usage (minute);

-- +goose Down
DROP TABLE egress_usage;
