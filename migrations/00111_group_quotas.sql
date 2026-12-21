-- +goose Up
-- Pooled team quotas (spec §5.8): limits a group and everything below it
-- share. A NULL limit means no pooled limit.
CREATE TABLE group_quotas (
    group_id          uuid        PRIMARY KEY REFERENCES groups (id) ON DELETE CASCADE,
    running_cores     integer     CHECK (running_cores >= 0),
    running_memory_gb integer     CHECK (running_memory_gb >= 0),
    running_igloos    integer     CHECK (running_igloos >= 0),
    total_disk_gb     integer     CHECK (total_disk_gb >= 0),
    gpus              integer     CHECK (gpus >= 0),
    team_templates    integer     CHECK (team_templates >= 0),
    sites             integer     CHECK (sites >= 0),
    version           integer     NOT NULL DEFAULT 1,
    updated_by        uuid        REFERENCES users (id) ON DELETE SET NULL,
    change_request_id uuid        REFERENCES change_requests (id) ON DELETE SET NULL,
    updated_at        timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX igloos_billing_group ON igloos (billing_group_id) WHERE billing_group_id IS NOT NULL;

-- +goose Down
DROP INDEX igloos_billing_group;
DROP TABLE group_quotas;
