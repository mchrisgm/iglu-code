-- +goose Up
-- What an igloo's save points take on its node's disk (spec §5.8 "Disk counts
-- rootfs plus snapshots"), as iglu-hostd last measured it (D-605). 0 until
-- measured, and on storage iglu-hostd cannot measure.
ALTER TABLE igloos ADD COLUMN save_points_bytes bigint NOT NULL DEFAULT 0 CHECK (save_points_bytes >= 0);

-- +goose Down
ALTER TABLE igloos DROP COLUMN save_points_bytes;
