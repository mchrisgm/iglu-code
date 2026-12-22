-- +goose Up
-- What usage costs (spec §14.3). Each row holds from effective_from until the
-- next row's; a row that has begun is never changed or removed, so what an
-- hour cost never changes.
CREATE TABLE usage_rates (
    id                      uuid             PRIMARY KEY DEFAULT uuidv7(),
    effective_from          timestamptz      NOT NULL UNIQUE,
    currency                text             NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    -- Whether running time is charged for what an igloo was given or for what
    -- it used of it.
    basis                   text             NOT NULL CHECK (basis IN ('allocated', 'used')),
    per_vcpu_hour_running   double precision NOT NULL CHECK (per_vcpu_hour_running >= 0),
    per_gb_ram_hour_running double precision NOT NULL CHECK (per_gb_ram_hour_running >= 0),
    per_gb_day_disk         double precision NOT NULL CHECK (per_gb_day_disk >= 0),
    -- Save points and sites' published snapshots.
    per_gb_day_snapshot     double precision NOT NULL CHECK (per_gb_day_snapshot >= 0),
    per_gb_day_archive      double precision NOT NULL CHECK (per_gb_day_archive >= 0),
    per_gb_day_backup       double precision NOT NULL CHECK (per_gb_day_backup >= 0),
    per_gb_egress           double precision NOT NULL CHECK (per_gb_egress >= 0),
    per_windows_vm_hour     double precision NOT NULL CHECK (per_windows_vm_hour >= 0),
    -- {"provider": price} and {"GPU model": price}; one not named is free.
    per_ai_request_json     jsonb            NOT NULL,
    per_gpu_hour_json       jsonb            NOT NULL,
    created_by              uuid             REFERENCES users (id) ON DELETE SET NULL,
    created_at              timestamptz      NOT NULL DEFAULT now(),
    change_request_id       uuid             REFERENCES change_requests (id) ON DELETE SET NULL
);

-- Every hour with its cost at the rates in force when it began; no currency
-- and no cost before the first rates.
CREATE VIEW usage_costs AS
WITH r AS (
    SELECT *, lead(effective_from) OVER (ORDER BY effective_from) AS effective_to FROM usage_rates
)
SELECT u.*, coalesce(r.currency, '') AS currency,
       coalesce(CASE r.basis WHEN 'used' THEN u.cpu_core_hours_used ELSE u.cpu_core_hours_alloc END * r.per_vcpu_hour_running, 0)::float8 AS cpu_cost,
       coalesce(CASE r.basis WHEN 'used' THEN u.mem_gb_hours_used ELSE u.mem_gb_hours_alloc END * r.per_gb_ram_hour_running, 0)::float8 AS memory_cost,
       coalesce(u.disk_gb_hours_rootfs / 24 * r.per_gb_day_disk, 0)::float8 AS disk_cost,
       coalesce((u.disk_gb_hours_snapshots + u.disk_gb_hours_published) / 24 * r.per_gb_day_snapshot, 0)::float8 AS snapshot_cost,
       coalesce(u.disk_gb_hours_archive / 24 * r.per_gb_day_archive, 0)::float8 AS archive_cost,
       coalesce(u.disk_gb_hours_backup / 24 * r.per_gb_day_backup, 0)::float8 AS backup_cost,
       coalesce(u.egress_gb * r.per_gb_egress, 0)::float8 AS egress_cost,
       coalesce((SELECT sum(e.value::float8 * (r.per_ai_request_json ->> e.key)::float8) FROM jsonb_each_text(u.ai_requests_json) e), 0)::float8 AS ai_cost,
       coalesce((SELECT sum(e.value::float8 * (r.per_gpu_hour_json ->> e.key)::float8) FROM jsonb_each_text(u.gpu_hours_json) e), 0)::float8 AS gpu_cost,
       coalesce(u.windows_vm_hours * r.per_windows_vm_hour, 0)::float8 AS windows_cost
FROM usage_hourly u LEFT JOIN r ON u.hour >= r.effective_from AND (r.effective_to IS NULL OR u.hour < r.effective_to);

-- +goose Down
DROP VIEW usage_costs;
DROP TABLE usage_rates;
