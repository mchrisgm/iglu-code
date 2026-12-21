-- +goose Up
-- Each Proxmox node's size as the capacity sampler last read it (spec §12.9).
-- Admission locks these rows while it checks and records a commitment, so
-- two starts cannot both take the last slot.
CREATE TABLE capacity_nodes (
    node          text        PRIMARY KEY,
    online        boolean     NOT NULL,
    cores         integer     NOT NULL,
    memory_mb     bigint      NOT NULL,
    -- The igloo storage (cluster.pve_storage) on this node, in GB.
    storage_gb    bigint      NOT NULL,
    storage_used_gb bigint    NOT NULL,
    sampled_at    timestamptz NOT NULL
);

-- The cluster's committed and used capacity every minute, kept 90 days;
-- after 7 days minutes are folded into hours (spec §12.9).
CREATE TABLE capacity_samples (
    at                timestamptz NOT NULL,
    hourly            boolean     NOT NULL DEFAULT false,
    cores             integer     NOT NULL,
    cores_committed   integer     NOT NULL,
    cores_used        real        NOT NULL,
    memory_mb         bigint      NOT NULL,
    memory_committed_mb bigint    NOT NULL,
    memory_used_mb    bigint      NOT NULL,
    disk_gb           bigint      NOT NULL,
    disk_committed_gb bigint      NOT NULL,
    disk_used_gb      bigint      NOT NULL,
    running_igloos    integer     NOT NULL,
    PRIMARY KEY (hourly, at)
);
CREATE INDEX capacity_samples_at ON capacity_samples (at);

-- +goose Down
DROP TABLE capacity_samples;
DROP TABLE capacity_nodes;
