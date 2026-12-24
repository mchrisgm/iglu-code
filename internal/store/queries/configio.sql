-- name: CurrentSigningKey :one
SELECT * FROM config_signing_keys WHERE retired_at IS NULL;

-- name: InsertSigningKey :exec
-- A second server making its first key at the same moment loses quietly
-- and reads the winner's.
INSERT INTO config_signing_keys (id, public_key, private_key_sealed) VALUES (@id, @public_key, @private_key_sealed)
ON CONFLICT DO NOTHING;

-- name: RememberSigningKey :exec
-- The public half of a Key Vault key, kept as a retired key: Iglu never signs
-- with this row, and the private half stays in the vault.
INSERT INTO config_signing_keys (id, public_key, private_key_sealed, retired_at) VALUES (@id, @public_key, '', now())
ON CONFLICT DO NOTHING;

-- name: UserPrincipalNames :many
-- How a bundle names people: the sign-in name at the company sign-in, else the address.
SELECT u.id, coalesce((SELECT i.login FROM identities i WHERE i.user_id = u.id AND i.provider = (SELECT company_provider()) ORDER BY i.linked_at LIMIT 1),
                      nullif(u.email, ''), '')::text AS upn
FROM users u;

-- name: TemplateMetadata :many
-- What a bundle carries of each official template version: never its disk, keys
-- or scans. Team templates are what people made, not configuration.
SELECT id, version, name, description, flavour, status, min_role, built_at FROM templates WHERE scope = 'official' ORDER BY id, version;

-- name: IglooConfigurations :many
-- What a bundle carries of each igloo (spec §13.4): its settings and names,
-- never its disk, agent or address. Everyone's, or one person's.
SELECT id, owner_id, name, description, workspace_kind, template_id, settings_json FROM igloos
WHERE sqlc.narg(owner_id)::uuid IS NULL OR owner_id = sqlc.narg(owner_id)
ORDER BY owner_id, name, id;

-- name: IglooDataConfigurations :many
-- The data sources attached to each igloo, everyone's or one person's.
SELECT a.igloo_id, s.slug, a.mode FROM data_attachments a JOIN data_sources s ON s.id = a.source_id
WHERE sqlc.narg(owner_id)::uuid IS NULL OR a.igloo_id IN (SELECT id FROM igloos WHERE owner_id = sqlc.narg(owner_id))
ORDER BY a.igloo_id, s.slug;

-- name: IglooSiteConfigurations :many
-- The sites each igloo hosts now, everyone's or one person's.
SELECT igloo_id, name, type, port, folder, exposure, audience_json FROM sites
WHERE ended_at IS NULL AND (sqlc.narg(owner_id)::uuid IS NULL OR owner_id = sqlc.narg(owner_id))
ORDER BY igloo_id, name;

-- name: IglooJobConfigurations :many
-- The jobs of each igloo, everyone's or one person's.
SELECT * FROM jobs WHERE sqlc.narg(owner_id)::uuid IS NULL OR owner_id = sqlc.narg(owner_id)
ORDER BY igloo_id, lower(name);

-- name: PresetConfigurations :many
-- Everyone's new-igloo presets, or one person's.
SELECT id, user_id, name, template_id, settings FROM igloo_presets
WHERE sqlc.narg(owner_id)::uuid IS NULL OR user_id = sqlc.narg(owner_id)
ORDER BY user_id, name;

-- name: InsertConfigExport :exec
INSERT INTO config_exports (selection_json, scope_json, sha256, created_by, path)
VALUES (@selection_json, @scope_json, @sha256, sqlc.narg(created_by), @path);

-- name: SigningKeyKnown :one
-- Whether a bundle's key is one of Iglu's own, in use or retired.
SELECT EXISTS (SELECT 1 FROM config_signing_keys WHERE id = $1);

-- name: KnownExternalGroups :many
-- Groups of the sign-in providers that Iglu has seen: held by someone who signed
-- in, sent over SCIM, already linked to a group, or already given a role.
SELECT provider, group_id AS ref FROM external_groups
UNION
SELECT 'oidc', id::text FROM scim_groups
UNION
SELECT provider, group_ref FROM group_external_links
UNION
SELECT CASE principal_type WHEN 'entra_group' THEN 'microsoft' ELSE 'oidc' END, principal_id FROM role_assignments WHERE principal_type IN ('entra_group', 'oidc_group');

-- name: InsertConfigImport :one
INSERT INTO config_imports (bundle, manifest_json, diff_json, created_by)
VALUES (@bundle, @manifest_json, @diff_json, sqlc.narg(created_by))
RETURNING id;

-- name: DeleteStaleConfigImports :exec
-- Dry runs nobody imported, or whose import was turned down: the bundle is
-- large and may name people.
DELETE FROM config_imports i WHERE i.created_at < @before AND (i.status = 'validated' OR i.status = 'proposed'
    AND NOT EXISTS (SELECT 1 FROM change_requests c WHERE c.id = i.change_request_id AND c.status = 'pending'));

-- name: ConfigImport :one
-- One whose change request was rejected, withdrawn or ran out waits for
-- nobody, so it reads as validated and can be proposed again.
SELECT i.bundle, (CASE WHEN i.status = 'proposed' AND c.status IS DISTINCT FROM 'pending' THEN 'validated' ELSE i.status END)::text AS status
FROM config_imports i LEFT JOIN change_requests c ON c.id = i.change_request_id
WHERE i.id = $1;

-- name: ProposeConfigImport :exec
-- The import waits as a change request.
UPDATE config_imports SET status = 'proposed', change_request_id = @change_request_id, mapping_json = @mapping_json
WHERE id = @id AND status <> 'applied';

-- name: ApplyConfigImport :exec
UPDATE config_imports SET status = 'applied', change_request_id = @change_request_id, mapping_json = @mapping_json
WHERE id = @id;

-- name: SaveIglooDefinition :one
INSERT INTO igloo_definitions (owner_id, name, description, template_id, settings_json, data_json, sites_json, jobs_json, created_by)
VALUES (@owner_id, @name, @description, @template_id, @settings_json, @data_json, @sites_json, @jobs_json, sqlc.narg(created_by))
ON CONFLICT (owner_id, name) DO UPDATE SET description = excluded.description, template_id = excluded.template_id,
    settings_json = excluded.settings_json, data_json = excluded.data_json, sites_json = excluded.sites_json, jobs_json = excluded.jobs_json, created_by = excluded.created_by, created_at = now()
RETURNING *;

-- name: IglooDefinitionsOf :many
SELECT * FROM igloo_definitions WHERE owner_id = @owner_id ORDER BY name;

-- name: IglooDefinition :one
SELECT * FROM igloo_definitions WHERE id = @id AND owner_id = @owner_id;

-- name: DeleteIglooDefinition :execrows
DELETE FROM igloo_definitions WHERE id = @id AND owner_id = @owner_id;

-- name: ConfigBackups :many
-- The scheduled backups made, newest first.
SELECT id, sha256, path, created_at FROM config_exports WHERE path <> '' ORDER BY created_at DESC LIMIT 200;

-- name: ConfigGit :one
SELECT * FROM config_git;

-- name: LockConfigGit :one
-- The server that holds the row is the one that talks to the repository.
SELECT * FROM config_git FOR UPDATE;

-- name: ClaimConfigGit :one
-- LockConfigGit for the background pass: no row when another server holds
-- it, or when nothing is due. A change that began before the last check may
-- have applied after it, hence the minute.
SELECT * FROM config_git g
WHERE g.repo <> @repo OR g.branch <> @branch OR g.checked_at IS NULL OR g.checked_at < now() - make_interval(secs => @every_seconds::int)
   OR EXISTS (SELECT 1 FROM change_requests c WHERE c.status = 'applied' AND c.git_commit = '' AND c.applied_at > g.checked_at - interval '1 minute')
FOR UPDATE SKIP LOCKED;

-- name: SaveConfigGit :exec
UPDATE config_git SET repo = @repo, branch = @branch, commit_sha = @commit_sha, committed_at = @committed_at, agreed_json = @agreed_json,
    drift_json = @drift_json, problem = @problem, checked_at = now();

-- name: ChangesForGit :many
-- The applied changes no commit carries yet, oldest first.
SELECT id FROM change_requests WHERE status = 'applied' AND git_commit = '' ORDER BY applied_at, id;

-- name: SetGitCommit :exec
UPDATE change_requests SET git_commit = @git_commit WHERE id = ANY(@ids::uuid[]);
