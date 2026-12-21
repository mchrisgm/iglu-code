-- +goose Up
-- When a site's health path was last asked. Every server runs the checker
-- (spec §15.3), so the interval between checks cannot live in one of them.
-- No foreign key: a new database runs this before sites exists (00205).
CREATE TABLE site_health_checks (
    site_id    uuid        PRIMARY KEY,
    checked_at timestamptz NOT NULL
);

-- +goose Down
DROP TABLE site_health_checks;
