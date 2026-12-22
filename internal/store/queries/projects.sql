-- name: InsertProject :one
INSERT INTO projects (name, slug, description, owner_id, group_id)
VALUES (@name, @slug, @description, @owner_id, @group_id)
RETURNING id;

-- name: ProjectSlugTaken :one
SELECT EXISTS (SELECT 1 FROM projects WHERE slug = @slug);

-- name: CountOwnedProjects :one
-- Projects a person owns that are not archived, against projects.max_projects.
SELECT count(*) FROM projects WHERE owner_id = @owner_id AND archived_at IS NULL;

-- name: Project :one
SELECT p.*, u.display_name AS owner_name, coalesce(g.name, '')::text AS group_name
FROM projects p JOIN users u ON u.id = p.owner_id LEFT JOIN groups g ON g.id = p.group_id
WHERE p.id = @id;

-- name: ProjectsOf :many
-- The projects a person owns or collaborates on; all of them for a manager.
SELECT p.*, u.display_name AS owner_name, coalesce(g.name, '')::text AS group_name,
    (SELECT count(*) FROM project_repos r WHERE r.project_id = p.id) AS repo_count,
    (SELECT count(*) FROM igloos i WHERE i.project_id = p.id) AS igloo_count
FROM projects p JOIN users u ON u.id = p.owner_id LEFT JOIN groups g ON g.id = p.group_id
WHERE @every::boolean OR p.owner_id = @user_id
   OR EXISTS (SELECT 1 FROM project_members m WHERE m.project_id = p.id AND m.user_id = @user_id)
ORDER BY p.archived_at IS NOT NULL, lower(p.name);

-- name: RestoreProject :one
-- Makes or updates the project with this slug, for a configuration import.
INSERT INTO projects (name, slug, description, owner_id, group_id)
VALUES (@name, @slug, @description, @owner_id, @group_id)
ON CONFLICT (slug) DO UPDATE SET name = excluded.name, description = excluded.description,
    owner_id = excluded.owner_id, group_id = excluded.group_id
RETURNING id;

-- name: UpdateProject :execrows
UPDATE projects SET name = @name, description = @description, group_id = @group_id
WHERE id = @id AND archived_at IS NULL;

-- name: MayOwnProject :one
-- Active and not being erased.
SELECT EXISTS (SELECT 1 FROM users u WHERE u.id = @id AND u.status = 'active'
    AND NOT EXISTS (SELECT 1 FROM privacy_erasures e WHERE e.user_id = u.id AND e.finished_at IS NULL));

-- name: SetProjectOwner :execrows
UPDATE projects SET owner_id = @owner_id WHERE id = @id AND owner_id = @was;

-- name: RemoveProjectMember :exec
DELETE FROM project_members WHERE project_id = @project_id AND user_id = @user_id;

-- name: KeepAsProjectMember :exec
-- A former owner stays as a collaborator, unless suspended or being erased.
INSERT INTO project_members (project_id, user_id, added_by)
SELECT @project_id, u.id, @added_by FROM users u WHERE u.id = @user_id AND u.status = 'active'
    AND NOT EXISTS (SELECT 1 FROM privacy_erasures e WHERE e.user_id = u.id AND e.finished_at IS NULL)
ON CONFLICT DO NOTHING;

-- name: ArchiveProject :execrows
UPDATE projects SET archived_at = now() WHERE id = @id AND archived_at IS NULL;

-- name: AddProjectRepo :execrows
INSERT INTO project_repos (project_id, provider, full_name, web_url, clone_url, created, added_by)
VALUES (@project_id, @provider, @full_name, @web_url, @clone_url, @created, @added_by)
ON CONFLICT DO NOTHING;

-- name: RepoNameUsed :one
-- Whether Iglu has linked or made a repository by this name anywhere.
SELECT EXISTS (SELECT 1 FROM project_repos WHERE lower(regexp_replace(full_name, '^.*/', '')) = lower(@name::text));

-- name: ProjectRepos :many
SELECT * FROM project_repos WHERE project_id = @project_id ORDER BY added_at, full_name;

-- name: RemoveProjectRepo :execrows
DELETE FROM project_repos WHERE project_id = @project_id AND provider = @provider AND full_name = @full_name;

-- name: ProjectMembers :many
SELECT m.user_id, u.display_name, coalesce(u.email, '')::text AS email, m.added_at
FROM project_members m JOIN users u ON u.id = m.user_id
WHERE m.project_id = @project_id ORDER BY lower(u.display_name);

-- name: SetProjectMembers :exec
-- Makes the members exactly user_ids (the owner never among them).
WITH gone AS (
    DELETE FROM project_members m WHERE m.project_id = @project_id AND NOT (m.user_id = ANY(@user_ids::uuid[]))
)
INSERT INTO project_members (project_id, user_id, added_by)
SELECT @project_id, u, @added_by FROM unnest(@user_ids::uuid[]) AS u
ON CONFLICT DO NOTHING;

-- name: ProjectIgloos :many
SELECT i.id, i.name, i.status, i.owner_id, u.display_name AS owner_name
FROM igloos i JOIN users u ON u.id = i.owner_id WHERE i.project_id = @project_id ORDER BY lower(i.name);

-- name: ProjectSites :many
SELECT s.id, s.name, s.igloo_id FROM sites s JOIN igloos i ON i.id = s.igloo_id
WHERE i.project_id = @project_id AND s.ended_at IS NULL ORDER BY s.name;

-- name: ActiveUsersByID :many
SELECT id FROM users WHERE id = ANY(@ids::uuid[]) AND status = 'active';

-- name: DeleteProject :exec
-- Only for a project whose repository could not be created, just made.
DELETE FROM projects WHERE id = @id;

-- name: InsertProjectSetup :exec
INSERT INTO project_setups (project_id, location_id, naming_rule_id, template_id, provider, full_name, visibility,
    default_branch, repo_step, team_step, commit_step, problem, protection_profile_id, protect_step, protect_problem)
VALUES (@project_id, @location_id, @naming_rule_id, @template_id, @provider, @full_name, @visibility,
    @default_branch, @repo_step, @team_step, @commit_step, @problem, @protection_profile_id, @protect_step, @protect_problem)
ON CONFLICT (project_id) DO UPDATE SET location_id = excluded.location_id, naming_rule_id = excluded.naming_rule_id,
    template_id = excluded.template_id, provider = excluded.provider, full_name = excluded.full_name,
    visibility = excluded.visibility, default_branch = excluded.default_branch, repo_step = excluded.repo_step,
    team_step = excluded.team_step, commit_step = excluded.commit_step, problem = excluded.problem,
    protection_profile_id = excluded.protection_profile_id, protect_step = excluded.protect_step,
    protect_problem = excluded.protect_problem, protect_checked_at = NULL, updated_at = now();

-- name: ProjectSetup :one
SELECT * FROM project_setups WHERE project_id = @project_id;

-- name: SetProjectSetupSteps :exec
UPDATE project_setups SET team_step = @team_step, commit_step = @commit_step, problem = @problem, updated_at = now()
WHERE project_id = @project_id;

-- name: ClaimOwedProtection :one
-- The next new repository whose default branch waits for its protection
-- (spec §10.1): its starter is in, or it has none and its first commit is
-- looked for again, less often the longer it takes. The claim lets every
-- Iglu server run this.
UPDATE project_setups SET protect_checked_at = now() WHERE project_id = (
    SELECT s.project_id FROM project_setups s
    WHERE s.protect_step = 'pending' AND s.commit_step IN ('done', 'skipped')
      AND (s.protect_checked_at IS NULL
           OR now() - s.protect_checked_at > greatest(interval '1 minute', least(interval '1 day', (now() - s.updated_at) / 10)))
    ORDER BY s.protect_checked_at NULLS FIRST
    FOR UPDATE SKIP LOCKED LIMIT 1)
RETURNING project_id;

-- name: SetProjectProtectStep :exec
UPDATE project_setups SET protect_step = @protect_step, protect_problem = @protect_problem, protect_checked_at = now()
WHERE project_id = @project_id;

-- name: ClaimProtectionRetry :one
-- Takes a failed or skipped step to run it again; a second press gets no row.
UPDATE project_setups SET protect_step = 'pending', protect_problem = '', protect_checked_at = now()
WHERE project_id = @project_id AND protection_profile_id <> '' AND protect_step IN ('failed', 'skipped')
RETURNING project_id;

-- name: OwedStarter :one
-- The initial commit the igloo's project still owes its new repository
-- (spec §10.1): pending until an igloo of the project runs, failed until
-- one succeeds.
SELECT p.id AS project_id, p.name AS project_name, s.provider, s.full_name, s.default_branch,
       t.id AS template_id, t.name AS template_name, t.source AS template_source, t.ref AS template_ref,
       i.owner_id, u.display_name AS author_name, coalesce(u.email, '')::text AS author_email
FROM igloos i
JOIN projects p ON p.id = i.project_id AND p.archived_at IS NULL
JOIN project_setups s ON s.project_id = p.id AND s.commit_step IN ('pending', 'failed')
JOIN repo_templates t ON t.id = s.template_id
JOIN users u ON u.id = i.owner_id
WHERE i.id = @igloo_id;

-- name: SetProjectCommitStep :exec
UPDATE project_setups SET commit_step = @commit_step, problem = @problem, updated_at = now()
WHERE project_id = @project_id;

-- name: InsertRepoTemplateArchive :exec
INSERT INTO repo_template_archives (sha256, sealed, bytes, files, uploaded_by)
VALUES (@sha256, @sealed, @bytes, @files, sqlc.narg(uploaded_by))
ON CONFLICT (sha256) DO UPDATE SET created_at = now();

-- name: RepoTemplateArchive :one
SELECT sealed FROM repo_template_archives WHERE sha256 = @sha256;

-- name: RepoTemplateArchiveExists :one
SELECT EXISTS (SELECT 1 FROM repo_template_archives WHERE sha256 = @sha256);

-- name: PurgeRepoTemplateArchives :many
-- Uploads over a day old that no template names, no change still to be
-- applied carries and no earlier version of a template would bring back.
DELETE FROM repo_template_archives a
WHERE a.created_at < now() - interval '24 hours'
  AND NOT EXISTS (SELECT 1 FROM repo_templates t WHERE t.ref = a.sha256)
  AND NOT EXISTS (SELECT 1 FROM change_requests c WHERE c.status IN ('pending', 'approved') AND strpos(c.body::text, a.sha256) > 0)
  AND NOT EXISTS (SELECT 1 FROM object_versions v WHERE v.object_type = 'repo_template' AND strpos(v.json::text, a.sha256) > 0)
RETURNING a.sha256;
