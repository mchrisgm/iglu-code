-- name: InsertIglooSetup :exec
INSERT INTO igloo_setup (igloo_id, provider, repo, ref, dir, file, sha256, config_json, state, updated_at)
VALUES (@igloo_id, @provider, @repo, @ref, @dir, @file, @sha256, @config_json, @state, @now);

-- name: CopyIglooSetup :exec
-- For an igloo that gets another's work folder: what the steps did there
-- came along, so they do not run again by themselves.
INSERT INTO igloo_setup (igloo_id, provider, repo, ref, dir, file, sha256, config_json, state, step, results_json, updated_at)
SELECT @to_igloo, s.provider, s.repo, s.ref, s.dir, s.file, s.sha256, s.config_json,
       CASE WHEN s.state IN ('pending', 'running') THEN 'undone' ELSE s.state END, s.step, s.results_json, @now
FROM igloo_setup s WHERE s.igloo_id = @from_igloo;

-- name: IglooSetup :one
SELECT * FROM igloo_setup WHERE igloo_id = @igloo_id;

-- name: IglooSetups :many
SELECT * FROM igloo_setup WHERE igloo_id = ANY(@igloo_ids::uuid[]);

-- name: IglooSetupByRun :one
-- An igloo speaks for its own steps alone.
SELECT * FROM igloo_setup WHERE run_id = @run_id AND igloo_id = @igloo_id;

-- name: OpenIglooSetups :many
-- Held: the igloo is cut off, or under an emergency stop, so nothing more
-- starts in it.
SELECT sqlc.embed(s), sqlc.embed(i),
       (i.network_cut_at IS NOT NULL OR EXISTS (SELECT 1 FROM ops_stop_items o JOIN ops_freezes f ON f.stop_id = o.stop_id WHERE o.igloo_id = i.id AND f.lifted_at IS NULL))::bool AS held
FROM igloo_setup s JOIN igloos i ON i.id = s.igloo_id
WHERE s.state IN ('pending', 'running') ORDER BY s.updated_at;

-- name: SetSetupSent :execrows
UPDATE igloo_setup SET state = 'running', run_id = @run_id, sent_at = @now, heard_at = NULL, updated_at = @now
WHERE igloo_id = @igloo_id AND step = @step AND run_id IS NULL AND state IN ('pending', 'running');

-- name: SetSetupHeard :exec
UPDATE igloo_setup SET heard_at = @now WHERE igloo_id = @igloo_id AND run_id = @run_id;

-- name: EndSetupStep :one
-- The step that ran is over, or could not begin. No row: said before, or
-- another took its place.
UPDATE igloo_setup SET state = @state, step = @step, results_json = results_json || @result::jsonb,
    run_id = NULL, sent_at = NULL, heard_at = NULL, updated_at = @now
WHERE igloo_id = @igloo_id AND run_id = @run_id AND state = 'running' RETURNING *;

-- name: RestartIglooSetup :exec
UPDATE igloo_setup SET ref = @ref, file = @file, sha256 = @sha256, config_json = @config_json, state = @state, step = @step, results_json = @results_json,
    run_id = NULL, sent_at = NULL, heard_at = NULL, updated_at = @now
WHERE igloo_id = @igloo_id;

-- name: LockIglooSetup :one
SELECT * FROM igloo_setup WHERE igloo_id = @igloo_id FOR UPDATE;

-- name: UndoIglooSetup :exec
UPDATE igloo_setup SET state = 'undone', step = 0, run_id = NULL, sent_at = NULL, heard_at = NULL, results_json = '[]', updated_at = @now
WHERE igloo_id = @igloo_id AND jsonb_array_length(coalesce(config_json->'setup', '[]')) > 0;

-- name: RedoIglooSetup :execrows
-- The repository is back after a reset, so its steps run again.
UPDATE igloo_setup SET state = 'pending', updated_at = @now
WHERE igloo_id = @igloo_id AND state = 'undone' AND provider = @provider AND repo = @repo AND dir = @dir;

-- name: SetupOutput :one
SELECT coalesce(data_json->>'output', '')::text AS output FROM igloo_events
WHERE igloo_id = @igloo_id AND kind = 'setup.step_ended' AND data_json->>'run' = @run::text ORDER BY id DESC LIMIT 1;

-- name: ForgetSetupOutput :execrows
-- What steps printed goes after 30 days, but not while it may be evidence.
UPDATE igloo_events e SET data_json = e.data_json - 'output' FROM igloos i
WHERE e.kind = 'setup.step_ended' AND e.ts < @before AND e.data_json ? 'output' AND i.id = e.igloo_id
    AND NOT EXISTS (SELECT 1 FROM igloos h WHERE h.legal_hold AND h.owner_id = i.owner_id);
