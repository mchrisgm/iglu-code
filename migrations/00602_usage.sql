-- +goose Up
-- Usage metering (spec §14.1, §14.2). What each igloo has and uses, once a
-- minute; kept 7 days. One row stands for one minute. Who the minute is billed
-- to is written with it, so a later change of owner, billing group or cost
-- centre never touches it. No foreign keys: the history outlives the igloo,
-- its owner's account and its group.
CREATE TABLE usage_samples (
    igloo_id          uuid        NOT NULL,
    minute            timestamptz NOT NULL,
    user_id           uuid        NOT NULL,
    billing_group_id  uuid,
    cost_centre       text        NOT NULL,
    igloo_name        text        NOT NULL,
    template_id       text        NOT NULL,
    status            text        NOT NULL,
    -- Whether its cores and memory count this minute.
    running           boolean     NOT NULL,
    cores             integer     NOT NULL,
    memory_mb         integer     NOT NULL,
    disk_gb           integer     NOT NULL,
    -- What the container used of them, as Proxmox reports it: cores in use.
    cpu_used          real        NOT NULL DEFAULT 0,
    memory_used_mb    integer     NOT NULL DEFAULT 0,
    save_points_bytes bigint      NOT NULL DEFAULT 0,
    archive_bytes     bigint      NOT NULL DEFAULT 0,
    backups_bytes     bigint      NOT NULL DEFAULT 0,
    -- Its sites' published snapshots.
    published_bytes   bigint      NOT NULL DEFAULT 0,
    gpu_model         text        NOT NULL DEFAULT '',
    gpus              integer     NOT NULL DEFAULT 0,
    windows           boolean     NOT NULL DEFAULT false,
    PRIMARY KEY (igloo_id, minute)
);
CREATE INDEX usage_samples_minute ON usage_samples (minute);

-- The same per hour, with traffic, AI requests and job time; kept
-- privacy.retention_usage_months (25 months). An hour is billed to whoever
-- its first minute was. GB are 2^30 bytes.
CREATE TABLE usage_hourly (
    igloo_id                uuid             NOT NULL,
    hour                    timestamptz      NOT NULL,
    user_id                 uuid             NOT NULL,
    billing_group_id        uuid,
    cost_centre             text             NOT NULL,
    igloo_name              text             NOT NULL,
    template_id             text             NOT NULL,
    cpu_core_hours_alloc    double precision NOT NULL,
    cpu_core_hours_used     double precision NOT NULL,
    mem_gb_hours_alloc      double precision NOT NULL,
    mem_gb_hours_used       double precision NOT NULL,
    disk_gb_hours_rootfs    double precision NOT NULL,
    disk_gb_hours_snapshots double precision NOT NULL,
    disk_gb_hours_archive   double precision NOT NULL,
    disk_gb_hours_backup    double precision NOT NULL,
    disk_gb_hours_published double precision NOT NULL,
    egress_gb               double precision NOT NULL,
    data_gb                 double precision NOT NULL,
    -- {"provider": requests}, and the bytes of all of them.
    ai_requests_json        jsonb            NOT NULL DEFAULT '{}',
    ai_gb                   double precision NOT NULL,
    site_requests           bigint           NOT NULL,
    site_gb                 double precision NOT NULL,
    job_hours               double precision NOT NULL,
    -- {"model": hours}, counting each GPU.
    gpu_hours_json          jsonb            NOT NULL DEFAULT '{}',
    windows_vm_hours        double precision NOT NULL,
    PRIMARY KEY (igloo_id, hour)
);
CREATE INDEX usage_hourly_hour ON usage_hourly (hour);
CREATE INDEX usage_hourly_user ON usage_hourly (user_id, hour);
CREATE INDEX usage_hourly_group ON usage_hourly (billing_group_id, hour);

-- What an igloo's backups take on the backup storage, as last listed (spec
-- §15.3 "Backups count toward the owner's storage metering").
ALTER TABLE igloos ADD COLUMN backups_bytes bigint NOT NULL DEFAULT 0 CHECK (backups_bytes >= 0);
-- Bytes the edge sent for a site.
ALTER TABLE site_request_hours ADD COLUMN bytes bigint NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE site_request_hours DROP COLUMN bytes;
ALTER TABLE igloos DROP COLUMN backups_bytes;
DROP TABLE usage_hourly;
DROP TABLE usage_samples;
