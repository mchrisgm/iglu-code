-- +goose Up
-- The egress proxy's connection log (spec §15.2): every decision, allowed or
-- refused, counted per igloo, destination, reason and minute, so a forensic
-- bundle holds it whichever server decided and after a restart. No foreign
-- keys, as egress_usage: the history outlives the igloo and its owner.
CREATE TABLE egress_decisions (
    igloo_id uuid        NOT NULL,
    user_id  uuid        NOT NULL,
    host     text        NOT NULL,
    port     integer     NOT NULL,
    reason   text        NOT NULL,
    minute   timestamptz NOT NULL,
    count    bigint      NOT NULL,
    PRIMARY KEY (igloo_id, host, port, reason, minute)
);
CREATE INDEX egress_decisions_minute ON egress_decisions (minute);

-- +goose Down
DROP TABLE egress_decisions;
