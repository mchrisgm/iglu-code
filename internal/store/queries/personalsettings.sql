-- name: LatestSettingsSync :one
SELECT * FROM user_settings_sync WHERE user_id = @user_id ORDER BY updated_at DESC, id LIMIT 1;

-- name: SettingsSyncVersions :many
SELECT v.*, coalesce(i.name, '')::text AS igloo_name FROM user_settings_sync v LEFT JOIN igloos i ON i.id = v.source_igloo_id
WHERE v.user_id = @user_id ORDER BY v.updated_at DESC, v.id;

-- name: InsertSettingsSync :exec
INSERT INTO user_settings_sync (id, user_id, files_enc, extensions_json, hash, updated_at, source_igloo_id)
VALUES (@id, @user_id, @files_enc, @extensions_json, @hash, @updated_at, @source_igloo_id);

-- name: PruneSettingsSync :exec
DELETE FROM user_settings_sync d WHERE d.user_id = @user_id AND d.id NOT IN (
    SELECT v.id FROM user_settings_sync v WHERE v.user_id = @user_id ORDER BY v.updated_at DESC, v.id LIMIT @keep);

-- name: UseSettingsSync :execrows
-- Makes an earlier version the newest, which new igloos start with.
UPDATE user_settings_sync SET updated_at = @now WHERE id = @id AND user_id = @user_id;

-- name: ClearSettingsSync :execrows
DELETE FROM user_settings_sync WHERE user_id = @user_id;

-- name: UserDotfiles :one
SELECT * FROM user_dotfiles WHERE user_id = @user_id;

-- name: SetUserDotfiles :exec
INSERT INTO user_dotfiles (user_id, provider, repo, script, updated_at) VALUES (@user_id, @provider, @repo, @script, @now)
ON CONFLICT (user_id) DO UPDATE SET provider = excluded.provider, repo = excluded.repo, script = excluded.script, updated_at = excluded.updated_at;

-- name: DeleteUserDotfiles :execrows
DELETE FROM user_dotfiles WHERE user_id = @user_id;

-- name: StartIglooPersonal :exec
-- An igloo's first configure: what it was given and what is still to come.
INSERT INTO igloo_personal (igloo_id, saved_hash, missing_extensions, extensions_due, dotfiles_due, exported_at, busy_until, repo_extensions_due)
VALUES (@igloo_id, @saved_hash, @missing_extensions, @extensions_due, @dotfiles_due, @now, @now,
    EXISTS (SELECT 1 FROM igloo_setup s WHERE s.igloo_id = @igloo_id AND s.config_json ? 'extensions'))
ON CONFLICT (igloo_id) DO UPDATE SET saved_hash = excluded.saved_hash, missing_extensions = excluded.missing_extensions,
    extensions_due = excluded.extensions_due, dotfiles_due = excluded.dotfiles_due, exported_at = excluded.exported_at, busy_until = excluded.busy_until,
    repo_extensions_due = excluded.repo_extensions_due;

-- name: EnsureIglooPersonal :exec
-- Igloos from before settings sync have no row yet. Windows has none.
INSERT INTO igloo_personal (igloo_id, exported_at, busy_until)
SELECT id, @now, @now FROM igloos WHERE status = 'running' AND workspace_kind <> 'vm_windows' ON CONFLICT DO NOTHING;

-- name: IglooPersonal :one
SELECT * FROM igloo_personal WHERE igloo_id = @igloo_id;

-- name: IglooPersonalRolledBack :exec
-- The disk went back to an earlier state: what is on it then is not news.
-- After a reset the igloo gets everything again, as a new one does.
UPDATE igloo_personal p SET saved_hash = '', files_due = @reset::boolean, extensions_due = extensions_due OR @reset, dotfiles_due = dotfiles_due OR @reset, tries = 0,
    repo_extensions_due = repo_extensions_due OR (@reset AND EXISTS (SELECT 1 FROM igloo_setup s WHERE s.igloo_id = p.igloo_id AND s.config_json ? 'extensions'))
WHERE p.igloo_id = @igloo_id;

-- name: ClaimIglooPersonal :many
-- Not one under an emergency stop: it may be compromised, so it gets nothing
-- of the person's and gives nothing to their other igloos.
UPDATE igloo_personal p SET busy_until = @until FROM igloos i
WHERE i.id = p.igloo_id AND p.igloo_id IN (
    SELECT q.igloo_id FROM igloo_personal q JOIN igloos j ON j.id = q.igloo_id
    WHERE j.status = 'running' AND q.busy_until <= @now AND j.network_cut_at IS NULL
      AND NOT EXISTS (SELECT 1 FROM ops_stop_items o JOIN ops_freezes f ON f.stop_id = o.stop_id WHERE o.igloo_id = j.id AND f.lifted_at IS NULL)
      AND (q.files_due OR q.extensions_due OR q.repo_extensions_due OR q.dotfiles_due OR q.exported_at <= @export_before)
    ORDER BY q.busy_until LIMIT @most FOR UPDATE OF q SKIP LOCKED)
RETURNING sqlc.embed(p), sqlc.embed(i);

-- name: HoldIglooPersonal :exec
-- Keeps other Iglu instances off the igloo until then, or lets them at it.
UPDATE igloo_personal SET busy_until = @until, tries = @tries WHERE igloo_id = @igloo_id;

-- name: IglooSettingsImported :exec
UPDATE igloo_personal SET saved_hash = @saved_hash, missing_extensions = @missing_extensions, files_due = false, exported_at = @now
WHERE igloo_id = @igloo_id;

-- name: IglooExtensionInstalled :exec
UPDATE igloo_personal SET missing_extensions = array_remove(missing_extensions, @extension::text) WHERE igloo_id = @igloo_id;

-- name: IglooPersonalDone :exec
-- Leaves only what is named to do.
UPDATE igloo_personal SET files_due = files_due AND @files::boolean, extensions_due = extensions_due AND @extensions::boolean,
    repo_extensions_due = repo_extensions_due AND @repo_extensions::boolean, dotfiles_due = dotfiles_due AND @dotfiles::boolean
WHERE igloo_id = @igloo_id;

-- name: IglooSettingsExported :execrows
-- One export wins when two ran at once.
UPDATE igloo_personal SET saved_hash = @saved_hash, exported_at = @now, problem = ''
WHERE igloo_id = @igloo_id AND saved_hash IS NOT DISTINCT FROM sqlc.narg('was');

-- name: IglooSettingsNotExported :execrows
-- Says whether the problem is a new one.
UPDATE igloo_personal SET problem = @problem WHERE igloo_id = @igloo_id AND problem <> @problem;

-- name: IglooSettingsChecked :exec
UPDATE igloo_personal SET exported_at = @now WHERE igloo_id = @igloo_id;
