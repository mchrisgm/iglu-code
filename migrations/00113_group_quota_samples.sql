-- +goose Up
-- What each group with quotas used, every five minutes, for the group page's
-- 30-day history and the 90% rule (spec §5.8). Kept 30 days.
CREATE TABLE group_quota_samples (
    group_id          uuid        NOT NULL REFERENCES groups (id) ON DELETE CASCADE,
    at                timestamptz NOT NULL,
    running_cores     integer     NOT NULL,
    running_memory_mb integer     NOT NULL,
    running_igloos    integer     NOT NULL,
    total_disk_gb     integer     NOT NULL,
    gpus              integer     NOT NULL,
    PRIMARY KEY (group_id, at)
);
CREATE INDEX group_quota_samples_at ON group_quota_samples (at);

-- +goose Down
DROP TABLE group_quota_samples;
