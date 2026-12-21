-- +goose Up
-- The gateways' data traffic counters as Iglu last read them (spec §8.7).
-- Every Iglu instance counts on from these, so traffic is recorded once and
-- a restart loses none.
CREATE TABLE data_flow_reads (
    node        text    NOT NULL,
    igloo_ip    inet    NOT NULL,
    target_ip   inet    NOT NULL,
    port        integer NOT NULL CHECK (port BETWEEN 0 AND 65535),
    connections bigint  NOT NULL,
    bytes_up    bigint  NOT NULL,
    bytes_down  bigint  NOT NULL,
    PRIMARY KEY (node, igloo_ip, target_ip, port)
);

-- +goose Down
DROP TABLE data_flow_reads;
