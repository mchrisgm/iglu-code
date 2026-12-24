-- +goose Up
-- The switches Save points and Reset had no effect, and an igloo, preset or
-- definition kept the "off" that was their default. They count from now on and
-- start as on (D-949), so an "off" nobody could have meant goes.
UPDATE igloos SET settings_json = settings_json - 'features.snapshots' - 'features.reset'
WHERE settings_json @> '{"features.snapshots": false}' OR settings_json @> '{"features.reset": false}';
UPDATE igloo_definitions SET settings_json = settings_json - 'features.snapshots' - 'features.reset'
WHERE settings_json @> '{"features.snapshots": false}' OR settings_json @> '{"features.reset": false}';
UPDATE igloo_presets SET settings = settings - 'features.snapshots' - 'features.reset'
WHERE settings @> '{"features.snapshots": false}' OR settings @> '{"features.reset": false}';

-- +goose Down
SELECT 1;
