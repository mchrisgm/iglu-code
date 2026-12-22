-- name: RepoLocations :many
SELECT * FROM repo_locations ORDER BY lower(name);

-- name: RepoLocation :one
SELECT * FROM repo_locations WHERE id = @id;

-- name: InsertRepoLocation :exec
INSERT INTO repo_locations (id, name, provider, org, ado_project, github_team_slug, default_visibility,
    allowed_visibilities, default_branch, branch_protection_profile_id, description, enabled)
VALUES (@id, @name, @provider, @org, @ado_project, @github_team_slug, @default_visibility,
    @allowed_visibilities, @default_branch, @branch_protection_profile_id, @description, @enabled);

-- name: UpdateRepoLocation :one
-- Changes a location only at the version the caller read.
UPDATE repo_locations SET name = @name, provider = @provider, org = @org, ado_project = @ado_project,
    github_team_slug = @github_team_slug, default_visibility = @default_visibility,
    allowed_visibilities = @allowed_visibilities, default_branch = @default_branch,
    branch_protection_profile_id = @branch_protection_profile_id, description = @description,
    enabled = @enabled, version = version + 1, updated_at = now()
WHERE id = @id AND version = @version
RETURNING id;

-- name: DeleteRepoLocation :execrows
-- Deletes a location only while no policy names it.
DELETE FROM repo_locations l WHERE l.id = @id
  AND NOT EXISTS (SELECT 1 FROM policies p WHERE p.fields->'projects.repo_locations' @> to_jsonb(l.id));

-- name: RepoTemplates :many
SELECT * FROM repo_templates ORDER BY source = 'builtin' DESC, lower(name);

-- name: RepoTemplate :one
SELECT * FROM repo_templates WHERE id = @id;

-- name: InsertRepoTemplate :exec
INSERT INTO repo_templates (id, name, description, source, ref, placeholders, suggested_igloo_template, enabled)
VALUES (@id, @name, @description, @source, @ref, @placeholders, @suggested_igloo_template, @enabled);

-- name: UpdateRepoTemplate :one
-- Changes a template only at the version the caller read; its source stays.
UPDATE repo_templates SET name = @name, description = @description, ref = @ref, placeholders = @placeholders,
    suggested_igloo_template = @suggested_igloo_template, enabled = @enabled, version = version + 1, updated_at = now()
WHERE id = @id AND version = @version
RETURNING id;

-- name: DeleteRepoTemplate :execrows
-- Deletes an uploaded or template-repository starter that no policy names;
-- built-in starters stay, and are switched off instead.
DELETE FROM repo_templates t WHERE t.id = @id AND t.source <> 'builtin'
  AND NOT EXISTS (SELECT 1 FROM policies p WHERE p.fields->'projects.repo_templates' @> to_jsonb(t.id));

-- name: BranchProtections :many
SELECT * FROM branch_protection_profiles ORDER BY lower(name);

-- name: BranchProtection :one
SELECT * FROM branch_protection_profiles WHERE id = @id;

-- name: InsertBranchProtection :exec
INSERT INTO branch_protection_profiles (id, name, description, require_pull_requests, min_reviewers, block_force_push, required_checks)
VALUES (@id, @name, @description, @require_pull_requests, @min_reviewers, @block_force_push, @required_checks);

-- name: UpdateBranchProtection :one
-- Changes a profile only at the version the caller read.
UPDATE branch_protection_profiles SET name = @name, description = @description, require_pull_requests = @require_pull_requests,
    min_reviewers = @min_reviewers, block_force_push = @block_force_push, required_checks = @required_checks,
    version = version + 1, updated_at = now()
WHERE id = @id AND version = @version
RETURNING id;

-- name: DeleteBranchProtection :execrows
-- Deletes a profile only while no location names it.
DELETE FROM branch_protection_profiles p WHERE p.id = @id
  AND NOT EXISTS (SELECT 1 FROM repo_locations l WHERE l.branch_protection_profile_id = p.id);

-- name: BranchProtectionProviders :many
-- The providers of the locations that name a profile.
SELECT DISTINCT provider FROM repo_locations WHERE branch_protection_profile_id = @id;
