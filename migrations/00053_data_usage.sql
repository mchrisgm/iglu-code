-- +goose Up
-- Connections and bytes each way per igloo, data source and hour (spec
-- §8.7), from the egress proxy for proxied targets and the gateway's
-- counters for the rest. Kept for metering (§14) and the data access report.
CREATE TABLE data_usage (
    igloo_id    uuid        NOT NULL,
    user_id     uuid        NOT NULL,
    source_id   uuid        NOT NULL REFERENCES data_sources (id) ON DELETE CASCADE,
    hour        timestamptz NOT NULL,
    connections bigint      NOT NULL DEFAULT 0,
    bytes_up    bigint      NOT NULL DEFAULT 0,
    bytes_down  bigint      NOT NULL DEFAULT 0,
    PRIMARY KEY (igloo_id, source_id, hour)
);
CREATE INDEX data_usage_source_hour ON data_usage (source_id, hour);
CREATE INDEX data_usage_hour ON data_usage (hour);

-- +goose Down
DROP TABLE data_usage;
