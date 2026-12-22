-- +goose Up
-- What egress_usage keeps after privacy.retention_edge_logs_days (spec
-- §21.1): counts per hour, until privacy.retention_usage_months. The host
-- stays only for AI services, whose usage reports read it; everything else is
-- summed under ''. No foreign keys, as egress_usage.
CREATE TABLE egress_usage_hours (
    igloo_id    uuid        NOT NULL,
    user_id     uuid        NOT NULL,
    host        text        NOT NULL DEFAULT '',
    hour        timestamptz NOT NULL,
    connections bigint      NOT NULL DEFAULT 0,
    bytes_up    bigint      NOT NULL DEFAULT 0,
    bytes_down  bigint      NOT NULL DEFAULT 0,
    -- An igloo can change hands, so its owner is part of the key.
    PRIMARY KEY (igloo_id, user_id, host, hour)
);
CREATE INDEX egress_usage_hours_hour ON egress_usage_hours (hour);

-- +goose Down
DROP TABLE egress_usage_hours;
