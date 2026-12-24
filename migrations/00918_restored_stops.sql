-- +goose Up
-- When a network_cut stop gave its igloos their network back (spec §15.1). Until
-- then it holds their cut, whatever another stop or a release does.
ALTER TABLE ops_stops ADD COLUMN restored_at timestamptz;

-- Stops from before: restored if somebody pressed it, or nothing it reached is cut.
UPDATE ops_stops s SET restored_at = now()
WHERE s.mode = 'network_cut' AND (
    EXISTS (SELECT 1 FROM audit_events a WHERE a.action = 'ops.emergency_stop_restore' AND a.target_id = s.id::text AND a.outcome = 'success')
    OR NOT EXISTS (SELECT 1 FROM ops_stop_items o JOIN igloos i ON i.id = o.igloo_id WHERE o.stop_id = s.id AND i.network_cut_at IS NOT NULL));

-- cut_by_stop says whether an emergency stop still holds an igloo's network cut.
CREATE FUNCTION cut_by_stop(igloo uuid) RETURNS boolean LANGUAGE sql STABLE AS $$
    SELECT EXISTS (SELECT 1 FROM ops_stop_items o JOIN ops_stops s ON s.id = o.stop_id
                   WHERE o.igloo_id = igloo AND o.status <> 'skipped' AND s.mode = 'network_cut' AND s.restored_at IS NULL)
$$;

-- +goose Down
DROP FUNCTION cut_by_stop(uuid);
ALTER TABLE ops_stops DROP COLUMN restored_at;
