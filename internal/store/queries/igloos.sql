-- name: UsedVMIDs :many
-- Container ids igloos already hold within a range, those of archives, of
-- restore drills and of team templates included.
SELECT vmid::int AS vmid FROM igloos WHERE vmid BETWEEN @first::int AND @last::int
UNION SELECT archive_vmid FROM igloos WHERE archive_vmid BETWEEN @first::int AND @last::int
UNION SELECT d.vmid FROM restore_drill_samples d WHERE d.vmid BETWEEN @first::int AND @last::int
UNION SELECT p.copy_vmid FROM template_publishes p WHERE p.copy_vmid BETWEEN @first::int AND @last::int
UNION SELECT p.template_vmid FROM template_publishes p WHERE p.template_vmid BETWEEN @first::int AND @last::int
UNION SELECT t.vmid FROM templates t WHERE t.scope = 'team' AND t.container_gone_at IS NULL AND t.vmid BETWEEN @first::int AND @last::int ORDER BY vmid;

-- name: SetIglooVMID :execrows
-- Gives an igloo its container id, once. One that comes back from its backup at
-- another site gets back the id it had (spec §15.3).
UPDATE igloos SET vmid = @vmid::int, vmid_at = CASE WHEN archive_is_backup THEN vmid_at ELSE now() END WHERE id = @id AND vmid IS NULL;

-- name: IgloosWithContainers :many
-- Igloos that should have a container on Proxmox.
SELECT id, vmid::int AS vmid, status, owner_id FROM igloos
-- One being created, restored or deleted, by another server perhaps, may have
-- none for a moment; if that lasts, the stuck check catches it.
WHERE vmid IS NOT NULL AND status NOT IN ('queued', 'creating', 'restoring', 'deleting', 'archived', 'error');

-- name: StuckIgloos :many
-- Igloos in a transitional state since before a time. An enrolled igloo waiting
-- for a free worker is not stuck, however long the queue.
SELECT id, status, owner_id FROM igloos
WHERE status IN ('creating', 'starting', 'configuring', 'cloning', 'stopping', 'saving', 'restoring', 'moving', 'deleting')
  AND status_at < @before
  AND NOT (status = 'configuring' AND status_detail = 'Waiting for the agent');

-- name: MarkIglooError :one
-- Puts an igloo in error with a readable reason, unless its status moved on.
-- One that is its archive (a resume failed) goes back to archived, and one that
-- was saved before it was archived or copied, back to saved: both are as good
-- as before. The archived one's owner is warned afresh before
-- it is deleted, as it may be past its last day by now.
UPDATE igloos SET status = CASE WHEN archived_at IS NOT NULL THEN 'archived'
                                WHEN status = 'saving' AND saved_at IS NOT NULL THEN 'saved' ELSE 'error' END,
    error = @error, status_detail = '', status_at = now(),
    archive_notice = CASE WHEN archived_at IS NULL THEN archive_notice ELSE '' END
WHERE id = @id AND status = @expected_status
RETURNING status;

-- name: InsertIglooEvent :exec
INSERT INTO igloo_events (igloo_id, kind, data_json) VALUES (@igloo_id, @kind, @data_json);

-- name: UpsertIglooOrphan :exec
INSERT INTO igloo_orphans (vmid, node, name, tags) VALUES (@vmid, @node, @name, @tags)
ON CONFLICT (vmid) DO UPDATE SET node = EXCLUDED.node, name = EXCLUDED.name, tags = EXCLUDED.tags, last_seen = now();

-- name: DeleteIglooOrphansExcept :exec
-- Forgets orphans that are gone from the cluster or now belong to an igloo.
DELETE FROM igloo_orphans WHERE NOT (vmid = ANY(coalesce(@vmids::int[], '{}')));

-- name: IglooOrphans :many
SELECT vmid, node, name, tags, first_seen, last_seen FROM igloo_orphans ORDER BY vmid;

-- name: InsertIgloo :one
-- A new igloo waits in the provision queue. It is a container or a virtual
-- machine as its template is (spec §12.18).
INSERT INTO igloos (owner_id, name, description, template_id, template_version, settings_json, repo_refs_json, moved_from, runtimes_json, billing_group_id, project_id, restore_from,
                    duplicate_from, practice, practice_tutorial, scm_providers, kind, pr_ref_json, import_node, had_admin, workspace_kind)
VALUES (@owner_id, @name, @description, @template_id, @template_version, @settings_json, coalesce(sqlc.narg(repo_refs_json)::jsonb, '[]'),
        sqlc.narg(moved_from), coalesce(sqlc.narg(runtimes_json)::jsonb, '{}'), sqlc.narg(billing_group_id), sqlc.narg(project_id), sqlc.narg(restore_from),
        sqlc.narg(duplicate_from), sqlc.narg(practice_tutorial)::text IS NOT NULL, sqlc.narg(practice_tutorial), coalesce(sqlc.narg(scm_providers)::text[], '{}'),
        CASE WHEN sqlc.narg(pr_ref_json)::jsonb IS NULL THEN 'normal' ELSE 'pr' END, coalesce(sqlc.narg(pr_ref_json)::jsonb, '{}'), sqlc.narg(import_node), @had_admin,
        coalesce((SELECT t.kind FROM templates t WHERE t.id = @template_id AND t.version = @template_version), 'lxc'))
RETURNING id;

-- name: AddIglooProvider :exec
-- A clone from a provider opens its hosts to the igloo in network mode none.
UPDATE igloos SET scm_providers = array_append(scm_providers, @provider::text)
WHERE id = @id AND NOT @provider::text = ANY(scm_providers);

-- name: IgloosAwaitingCopy :one
-- How many igloos not yet built are to be copied from this one (spec §25.1).
SELECT count(*) FROM igloos
WHERE duplicate_from->>'igloo' = @source::text AND status IN ('waiting', 'queued', 'creating');

-- name: ClearIglooMovedFrom :exec
-- The work folder was not copied, so there is no old igloo to offer to delete.
UPDATE igloos SET moved_from = NULL WHERE id = @id;

-- name: ClaimQueuedIgloo :one
-- Takes the igloo that has waited longest off the provision queue. SKIP
-- LOCKED lets every Iglu instance take a different one.
-- waited_seconds is how long it was queued, for /metrics (spec §19.2). An
-- archived igloo queued to be restored has waited since then, not since it was
-- made.
WITH next AS (
    SELECT id, status_at FROM igloos WHERE status = 'queued'
    ORDER BY CASE WHEN archived_at IS NULL THEN created_at ELSE status_at END, id
    FOR UPDATE SKIP LOCKED LIMIT 1)
UPDATE igloos i SET status = CASE WHEN archived_at IS NULL THEN 'creating' ELSE 'restoring' END, status_detail = '', error = '', status_at = now()
FROM next WHERE i.id = next.id
RETURNING i.id, i.status, extract(epoch FROM now() - next.status_at)::float8 AS waited_seconds;

-- name: ProvisionPlan :one
-- What provisioning needs to know about one igloo and its template.
SELECT i.id, i.short_id, i.owner_id, i.name, i.settings_json, i.vmid, i.node, i.ip, i.mac, i.restore_from,
       i.duplicate_from, i.archived_at, i.archive_ip, i.archive_is_backup, i.archive_vmid, i.import_node,
       -- The owner's sign-in name: at the company sign-in, else at another provider.
       coalesce((SELECT login FROM identities d WHERE d.user_id = i.owner_id
                 ORDER BY d.provider <> (SELECT company_provider()), d.linked_at LIMIT 1), '')::text AS upn,
       i.template_id, i.template_version, i.practice, i.workspace_kind,
       t.vmid AS template_vmid, t.status AS template_status
FROM igloos i
LEFT JOIN templates t ON t.id = i.template_id AND t.version = i.template_version
WHERE i.id = @id;

-- name: SetIglooNode :exec
UPDATE igloos SET node = @node WHERE id = @id;

-- name: SetIglooDetail :exec
-- Says which step an igloo is on. Progress restarts its stuck timer, so a slow
-- build or copy is not judged stuck.
UPDATE igloos SET status_detail = @detail, status_at = now() WHERE id = @id AND status = @status;

-- name: MoveIglooStatus :execrows
-- Moves an igloo on to its next status, unless something else moved it. An igloo
-- that starts running starts its idle time afresh; one coming back from a save
-- (an autosave, a save point) does not, or autosaves would keep it awake. One
-- that runs is no longer its archive.
UPDATE igloos SET status = @status, status_detail = @detail, status_at = now(),
    saved_at = CASE WHEN @status = 'saved' THEN coalesce(saved_at, now()) WHEN @status IN ('running', 'stopped') THEN NULL ELSE saved_at END,
    archived_at = CASE WHEN @status = 'running' THEN NULL ELSE archived_at END,
    programs_point = CASE WHEN @status IN ('running', 'stopped') THEN NULL ELSE programs_point END,
    last_active_at = CASE WHEN @status = 'running' AND status <> 'saving' THEN greatest(last_active_at, now()) ELSE last_active_at END
WHERE id = @id AND status = @expected_status;

-- name: SetProgramsPoint :exec
-- The save point an igloo that is being saved resumes from with its programs
-- running (spec §12.18). Running or stopping again ends it.
UPDATE igloos SET programs_point = @name::text WHERE id = @id;

-- name: UpsertTemplate :exec
INSERT INTO templates (id, version, name, description, flavour, status, vmid, built_at, apps, kind, gpu_driver, node_labels)
VALUES (@id, @version, @name, @description, @flavour, @status, @vmid, coalesce(sqlc.narg(built_at)::timestamptz, now()),
    coalesce(sqlc.narg(apps)::text[], '{vscode}'), coalesce(sqlc.narg(kind)::text, 'lxc'), @gpu_driver, coalesce(sqlc.narg(node_labels)::text[], '{}'))
ON CONFLICT (id, version) DO NOTHING;

-- name: EnrolCandidate :one
-- The igloo that may enrol from an address and MAC: starting, and not yet
-- enrolled, or coming up on a disk that went back to a save point. Locked, so
-- one enrolment wins.
SELECT i.id, i.status_at, i.template_id, i.template_version, i.workspace_kind, (i.agent_token_hash IS NOT NULL)::boolean AS enrolled, i.agent_cert_fingerprint,
       t.build_id AS template_build_id, t.enrol_key_hash AS template_key_hash
FROM igloos i
LEFT JOIN templates t ON t.id = i.template_id AND t.version = i.template_version
WHERE i.ip = @ip AND i.mac = @mac
  AND (i.status = 'starting' AND i.agent_token_hash IS NULL OR i.status IN ('starting', 'restoring') AND i.agent_rolled_back)
FOR UPDATE OF i;

-- name: EnrolIgloo :execrows
UPDATE igloos SET agent_token_hash = @token_hash, agent_cert_fingerprint = @cert_fingerprint,
    agent_control_sealed = @control_sealed, status = 'configuring', status_detail = 'Waiting for the agent', status_at = now()
WHERE id = @id AND status = 'starting' AND agent_token_hash IS NULL;

-- name: ReenrolIgloo :execrows
-- New credentials for an igloo whose disk went back to a save point. Its start
-- goes on; rotating them there proves that the agent has them.
UPDATE igloos SET agent_token_hash = @token_hash, agent_control_sealed = @control_sealed
WHERE id = @id AND status IN ('starting', 'restoring') AND agent_rolled_back;

-- name: AgentRolledBack :exec
-- An update of its agent that has not been heard of yet goes with the disk.
WITH unheard AS (DELETE FROM agent_rollout_igloos d WHERE d.igloo_id = @id AND d.ok IS NULL)
UPDATE igloos SET agent_rolled_back = true WHERE id = @id;

-- name: ClaimEnrolledIgloo :one
-- Takes the igloo that enrolled longest ago for its first configure (spec
-- §12.2 step 7). The new detail marks it taken; SKIP LOCKED lets every Iglu
-- instance take a different one.
UPDATE igloos SET status_detail = 'Checking the agent', status_at = now()
WHERE id = (
    SELECT id FROM igloos
    WHERE status = 'configuring' AND status_detail = 'Waiting for the agent'
    ORDER BY status_at, id
    FOR UPDATE SKIP LOCKED LIMIT 1)
RETURNING id, owner_id, name, node, vmid, ip, agent_cert_fingerprint, agent_control_sealed, settings_json, repo_refs_json, moved_from, runtimes_json, restore_from, duplicate_from, archived_at, import_node, workspace_kind;

-- name: SetIglooSettingsHash :exec
-- Records the hash of the configuration the agent last applied, which the
-- reconcile loop compares (spec §12.5).
UPDATE igloos SET settings_hash = @settings_hash WHERE id = @id;

-- name: SetIglooAgentVersion :exec
UPDATE igloos SET agent_version = @agent_version, agent_protocol = @agent_protocol WHERE id = @id;

-- name: AgentControls :many
-- Every sealed control token, for rotate-keys.
SELECT id, agent_control_sealed FROM igloos WHERE agent_control_sealed IS NOT NULL;

-- name: ResealAgentControl :execrows
UPDATE igloos SET agent_control_sealed = @control_sealed
WHERE id = @id AND agent_control_sealed = @was;

-- name: UnenrolledIgloos :many
-- Igloos started and waiting to enrol, for the mock agent (spec §30).
SELECT i.id, i.ip, i.mac, COALESCE(t.build_id, '') AS build_id
FROM igloos i
LEFT JOIN templates t ON t.id = i.template_id AND t.version = i.template_version
WHERE i.status = 'starting' AND i.agent_token_hash IS NULL AND i.ip IS NOT NULL AND i.mac IS NOT NULL
UNION ALL -- and those a restore drill started
SELECT d.id, d.ip, d.mac, COALESCE(t.build_id, '')
FROM restore_drill_samples d LEFT JOIN igloos i ON i.id = d.igloo_id
LEFT JOIN templates t ON t.id = i.template_id AND t.version = i.template_version
WHERE d.result = '' AND d.booted_at IS NOT NULL AND d.control_sealed IS NULL AND d.ip IS NOT NULL AND d.mac IS NOT NULL
UNION ALL -- and the copies that become team templates
SELECT p.id, p.ip, p.mac, COALESCE(t.build_id, '')
FROM template_publishes p LEFT JOIN igloos i ON i.id = p.igloo_id
LEFT JOIN templates t ON t.id = i.template_id AND t.version = i.template_version
WHERE p.status = 'cleaning' AND p.booted_at IS NOT NULL AND p.control_sealed IS NULL AND p.ip IS NOT NULL AND p.mac IS NOT NULL;

-- name: RegisterTemplate :execrows
-- Registers a built template version with its enrolment key (spec §12.7). Every
-- version of a template is of one kind, as igloos move between versions.
INSERT INTO templates (id, version, name, description, flavour, vmid, build_id, enrol_key_hash, agent_version,
    package_manifest_json, sbom_ref, sbom_json, apps, node_labels, kind, gpu_driver)
SELECT @id, @version, @name, @description, @flavour, @vmid::int, @build_id, @enrol_key_hash::bytea, @agent_version,
    @package_manifest_json::jsonb, @sbom_ref, sqlc.narg(sbom_json)::jsonb, @apps::text[], @node_labels::text[], @kind::text, @gpu_driver::text
WHERE NOT EXISTS (SELECT 1 FROM templates t WHERE t.id = @id AND t.kind <> @kind::text);

-- name: SetTemplateEnrolKey :exec
-- Gives the mock template a build id and enrolment key (spec §30).
UPDATE templates SET build_id = @build_id, enrol_key_hash = @enrol_key_hash
WHERE id = @id AND version = @version;

-- name: ReconcileTargets :many
-- Running igloos, for the reconcile loop (spec §12.5): all, or one as it is now.
SELECT i.id, i.owner_id, i.node, i.vmid, i.ip, i.agent_cert_fingerprint, i.agent_control_sealed, i.settings_json, i.settings_hash,
       i.created_at, i.status_at, i.last_active_at, u.status AS owner_status, i.policy_versions_json,
       i.name, i.template_id, i.template_version, i.apps_json,
       (CASE WHEN t.status = 'blocked' THEN t.blocked_at END)::timestamptz AS template_blocked_at,
       (i.network_cut_at IS NOT NULL)::boolean AS network_cut, i.practice, i.billing_group_id, i.workspace_kind, i.gpu_json,
       (SELECT min(a.allocated_at) FROM gpu_allocations a WHERE a.igloo_id = i.id)::timestamptz AS gpu_since
FROM igloos i JOIN users u ON u.id = i.owner_id
LEFT JOIN templates t ON t.id = i.template_id AND t.version = i.template_version
WHERE i.status = 'running' AND i.vmid IS NOT NULL AND i.ip IS NOT NULL AND i.node <> ''
  AND (sqlc.narg(id)::uuid IS NULL OR i.id = sqlc.narg(id))
ORDER BY i.id;

-- name: IglooDataFilesHash :one
SELECT data_files_hash FROM igloos WHERE id = @id;

-- name: SetIglooDataFilesHash :exec
-- The data files the igloo's agent last took; '' sends them again.
UPDATE igloos SET data_files_hash = @data_files_hash WHERE id = @id;

-- name: DriveAwaited :one
-- Whether an igloo on the node may be about to bind a data source's drive,
-- or binds it without having been judged this pass: its mount stays. Only
-- the database knows of a start on another Iglu instance (spec §8.5).
SELECT EXISTS (
    SELECT 1 FROM igloos i
    JOIN data_attachments a ON a.igloo_id = i.id
    JOIN data_sources s ON s.id = a.source_id
    WHERE i.node = @node AND s.slug = @slug
      AND i.status IN ('creating', 'starting', 'configuring', 'cloning', 'running', 'stopping', 'saving', 'restoring')
      AND (i.id = ANY(@judged::uuid[])) IS NOT TRUE
      -- A per-igloo mount is only its own igloo's.
      AND (@igloo::text = '' OR i.id::text = @igloo::text));

-- name: SetIglooPolicyVersions :exec
-- Records the policy versions behind an igloo's entitlements (spec §13.2).
UPDATE igloos SET policy_versions_json = @policy_versions_json WHERE id = @id;

-- name: IgloosWithUpdate :many
-- Igloos whose template has a current version built after theirs, with the
-- newest such version (spec §12.7, §22).
SELECT i.id, i.owner_id, i.name, n.version AS update_version
FROM igloos i
JOIN templates mine ON mine.id = i.template_id AND mine.version = i.template_version
JOIN LATERAL (
    SELECT version FROM templates n
    WHERE n.id = i.template_id AND n.status = 'current' AND n.built_at > mine.built_at
    ORDER BY n.built_at DESC, n.version DESC LIMIT 1
) n ON true
WHERE i.status NOT IN ('deleting', 'archived')
ORDER BY i.id;

-- name: UserStatus :one
SELECT status FROM users WHERE id = $1;

-- name: ReclampIglooSettings :execrows
-- Stores settings re-clamped to shrunk entitlements, unless they changed
-- meanwhile.
UPDATE igloos SET settings_json = @settings_json WHERE id = @id AND settings_json = @was;

-- name: IglooByID :one
SELECT * FROM igloos WHERE id = @id;

-- name: IgloosOf :many
-- A person's igloos, newest first.
SELECT * FROM igloos WHERE owner_id = @owner_id ORDER BY created_at DESC, id;

-- name: LockIglooStatus :one
-- An action holds the igloo's row from before admission, so two calls at once
-- cannot both act on the status they read (spec §12.9 "No races").
SELECT status FROM igloos WHERE id = @id FOR NO KEY UPDATE;

-- name: BeginIglooAction :one
-- Moves an igloo into an action's transitional status, unless its status is
-- not the one the action starts from. The status is the igloo's lock: one
-- action at a time, across every Iglu instance (spec §12.1).
UPDATE igloos SET status = @status, status_detail = @detail, status_at = now(), error = ''
WHERE id = @id AND status = @expected_status
RETURNING *;

-- name: PurgeIdempotencyKeys :exec
-- Forgets a person's keys older than a day.
DELETE FROM idempotency_keys WHERE user_id = @user_id AND created_at < now() - interval '24 hours';

-- name: ClaimIdempotencyKey :execrows
-- Takes a key for a request; no row when the key was already used.
INSERT INTO idempotency_keys (user_id, key, operation, target) VALUES (@user_id, @key, @operation, @target)
ON CONFLICT (user_id, key) DO NOTHING;

-- name: IdempotencyKey :one
SELECT operation, target, status, body FROM idempotency_keys WHERE user_id = @user_id AND key = @key;

-- name: FinishIdempotencyKey :exec
UPDATE idempotency_keys SET status = @status, body = @body WHERE user_id = @user_id AND key = @key;

-- name: ForgetIdempotencyKey :exec
DELETE FROM idempotency_keys WHERE user_id = @user_id AND key = @key;

-- name: KeepIgloo :exec
-- Keeps an igloo's record until the transaction ends. A deletion locks the
-- igloo and then what hangs on it, so a transaction that changes something of
-- an igloo and then writes an event of it starts here: the other way round, the
-- two wait for each other and one of them fails.
SELECT FROM igloos WHERE id = @id FOR KEY SHARE;

-- name: DeleteIgloo :execrows
-- Removes an igloo's record once its container is gone (spec §12.6). Its
-- events go with it; the audit log keeps the deletion.
DELETE FROM igloos WHERE id = @id AND status = 'deleting';

-- name: TemplateBlockedAt :one
-- When the igloo's template version was blocked; empty when it is not.
SELECT blocked_at FROM templates WHERE id = @template_id AND version = @version AND status = 'blocked';

-- name: IgloosOfLongSuspended :many
-- Igloos whose owners have been suspended since before @before, which may be
-- deleted (spec §4): not on legal hold, nor their jobs, not cut off from the network, not busy.
-- Nor while the SCIM directory says that they work at the firm (extension spec §36.4).
SELECT i.id FROM igloos i JOIN users u ON u.id = i.owner_id
WHERE u.status = 'suspended' AND u.suspended_at < @before AND NOT directory_vouches(u.id) AND NOT i.legal_hold AND i.network_cut_at IS NULL
  AND i.status IN ('queued', 'running', 'stopped', 'saved', 'archived', 'error')
  AND NOT EXISTS (SELECT 1 FROM jobs j JOIN igloos h ON h.owner_id = j.owner_id AND h.legal_hold WHERE j.igloo_id = i.id)
ORDER BY i.id;

-- name: LockOwnerIgloos :exec
-- Serialises creating igloos for one person, so the count limits hold when
-- two requests arrive together.
SELECT pg_advisory_xact_lock(hashtextextended('igloos.create:' || @owner_id::text, 0));

-- name: CountIgloosOf :one
-- How many igloos a person has (pull request igloos count separately), and
-- how many of them are running, on their way to running, or waiting to.
-- A quarantined igloo still counts, unless an admin excluded it (§15.2).
-- Practice igloos never count (§29.3).
SELECT count(*) FILTER (WHERE kind = 'normal' AND NOT COALESCE((quarantine_json->>'quota_excluded')::boolean, false)) AS total,
       count(*) FILTER (WHERE kind = 'pr' AND NOT COALESCE((quarantine_json->>'quota_excluded')::boolean, false)) AS prs,
       count(*) FILTER (WHERE status NOT IN ('stopped', 'saved', 'archived', 'error', 'deleting', 'quarantined') OR wait_action IS NOT NULL) AS running
FROM igloos WHERE owner_id = @owner_id AND NOT practice;

-- name: PRIgloos :many
-- The pull request igloos to look after (spec §11.2): those of one pull
-- request, or with no provider all of them. repo is how the repository's full
-- name ends: a webhook of Azure DevOps leaves the organisation out. A name has
-- no case at either provider.
SELECT id FROM igloos
WHERE kind = 'pr' AND status <> 'deleting'
  AND (@provider::text = '' OR (pr_ref_json->>'provider' = @provider AND right(lower(pr_ref_json->>'repo'), length(@repo::text)) = lower(@repo::text) AND (pr_ref_json->>'number')::int = @number::int))
ORDER BY id;

-- name: LockPRIgloo :one
SELECT * FROM igloos WHERE id = @id AND kind = 'pr' FOR UPDATE;

-- name: SetIglooPR :exec
UPDATE igloos SET pr_ref_json = @pr_ref_json WHERE id = @id;

-- name: KeepPRIgloo :one
-- Makes a pull request igloo a normal one (spec §11.2, "Keep").
UPDATE igloos SET kind = 'normal' WHERE id = @id AND kind = 'pr' AND status <> 'deleting' RETURNING *;

-- name: LatestTemplates :many
-- The version new igloos get of each template (spec §12.7): the newest one
-- that is not blocked, or the newest when every version is blocked. Team
-- templates (spec §12.16) are among them, for whoever may use them.
SELECT DISTINCT ON (id) id, version, name, description, flavour, status, built_at, scanned_at, vuln_summary_json, apps, kind,
       scope, based_on_template_id, disk_gb, gpu_driver
FROM templates WHERE deleted_at IS NULL ORDER BY id, status = 'blocked', built_at DESC, version DESC;

-- name: PresetsOf :many
-- A person's new-igloo presets, by name (spec §6).
SELECT * FROM igloo_presets WHERE user_id = @user_id ORDER BY name;

-- name: LockPresetsOf :exec
-- Serialises saving presets for one person, so the limit of five holds.
SELECT pg_advisory_xact_lock(hashtextextended('igloo_presets:' || @user_id::text, 0));

-- name: CountPresetsOtherThan :one
SELECT count(*) FROM igloo_presets WHERE user_id = @user_id AND name <> @name;

-- name: UpsertPreset :one
INSERT INTO igloo_presets (user_id, name, template_id, settings)
VALUES (@user_id, @name, @template_id, @settings)
ON CONFLICT (user_id, name) DO UPDATE SET template_id = excluded.template_id, settings = excluded.settings, updated_at = now()
RETURNING *;

-- name: DeletePreset :execrows
DELETE FROM igloo_presets WHERE id = @id AND user_id = @user_id;

-- name: EditIglooSettings :one
-- Stores an igloo's edited settings while it is running, stopped or saved
-- and its settings are still those the edit started from (spec §5.4).
UPDATE igloos SET settings_json = @settings_json
WHERE id = @id AND settings_json = @was AND status IN ('running', 'stopped', 'saved')
RETURNING *;

-- name: AgentVersions :many
-- How many igloos run each agent version, for System status (spec §19.1).
SELECT agent_version, max(agent_protocol)::int AS agent_protocol, count(*)::int AS igloos FROM igloos WHERE agent_version <> '' GROUP BY agent_version ORDER BY agent_version;

-- name: TemplateCodeServers :many
-- Each template version's code-server, from its package manifest.
SELECT id, version, coalesce(package_manifest_json->>'code-server', '')::text AS code_server FROM templates ORDER BY id, version;

-- name: IglooStatusCounts :many
-- How many igloos are in each status, for /metrics (spec §19.2).
SELECT status, count(*)::int AS igloos FROM igloos GROUP BY status;

-- name: IglooTemplateCounts :many
-- How many igloos were made from each template version, for /metrics.
SELECT template_id, template_version, count(*)::int AS igloos FROM igloos
WHERE template_id <> '' GROUP BY template_id, template_version;

-- name: IglooTimeline :many
-- An igloo's events of the given kinds, newest first, before the event id
-- @before (0 for the newest), with the display name of whoever caused each
-- (spec §19.3).
SELECT e.id, e.ts, e.kind, e.data_json, coalesce(u.display_name, '')::text AS by_name
FROM igloo_events e
LEFT JOIN users u ON u.id::text = e.data_json->>'by'
WHERE e.igloo_id = @igloo_id AND e.kind = ANY(@kinds::text[]) AND (@before::bigint = 0 OR e.id < @before::bigint)
ORDER BY e.id DESC
LIMIT @lim;

-- name: TemplateVersions :many
-- Every template version, newest build first within a template, with the
-- igloos built from it (spec §12.7).
SELECT t.id, t.version, t.name, t.description, t.flavour, t.status, t.vmid, t.built_at, t.agent_version, t.blocked_at,
       t.scanned_at, t.vuln_summary_json, t.kind, t.gpu_driver, t.scope, t.deleted_at,
       (SELECT count(*) FROM igloos i WHERE i.template_id = t.id AND i.template_version = t.version) AS igloos
FROM templates t ORDER BY t.id, t.built_at DESC, t.version DESC;

-- name: SetTemplateStatus :one
-- The grace period of a blocked version counts from when it was first blocked.
UPDATE templates t SET status = @status, status_note = '',
    blocked_at = CASE WHEN @status = 'blocked' THEN coalesce(t.blocked_at, now()) END
FROM (SELECT status FROM templates WHERE id = @id AND version = @version AND deleted_at IS NULL FOR UPDATE) was
WHERE t.id = @id AND t.version = @version
RETURNING was.status AS was;

-- name: StoreTemplateScan :one
-- Keeps a version's newest vulnerability summary; a current version is
-- deprecated when the caller found it over the threshold (spec §12.7).
UPDATE templates t SET vuln_summary_json = @summary, scanned_at = now(),
    status = CASE WHEN @deprecate::boolean AND t.status = 'current' THEN 'deprecated' ELSE t.status END,
    status_note = CASE WHEN @deprecate::boolean AND t.status = 'current' THEN @note ELSE t.status_note END
FROM (SELECT status FROM templates WHERE id = @id AND version = @version FOR UPDATE) was
WHERE t.id = @id AND t.version = @version
RETURNING was.status AS was;

-- name: GitCredentialIgloo :one
-- The igloo a git credential request comes from: its agent token and its
-- address must both match (spec §10).
SELECT i.id, i.owner_id, i.status, u.status AS owner_status
FROM igloos i JOIN users u ON u.id = i.owner_id
WHERE i.agent_token_hash = @token_hash AND i.ip = @ip;

-- name: LockIglooForGit :exec
-- Holds the igloo's row, so instances count its git credentials in turn.
SELECT 1 FROM igloos WHERE id = @igloo_id FOR UPDATE;

-- name: TakeGitCredential :one
-- Under the limit, records one more git credential for the igloo; run after
-- LockIglooForGit in the same transaction, so the count is current.
WITH gone AS (DELETE FROM git_credential_issues WHERE git_credential_issues.igloo_id = @igloo_id::uuid AND issued_at <= now() - interval '1 hour'),
recent AS (SELECT count(*) AS n FROM git_credential_issues WHERE igloo_id = @igloo_id AND issued_at > now() - interval '1 hour'),
taken AS (INSERT INTO git_credential_issues (igloo_id) SELECT @igloo_id::uuid FROM recent WHERE recent.n < @per_hour::bigint RETURNING 1)
SELECT (SELECT count(*) FROM taken) = 1 AS taken;

-- name: CutIglooNetwork :one
-- Marks an igloo's network cut (spec §15), so the reconciler keeps the cut
-- firewall; returns whether it was already cut.
UPDATE igloos SET network_cut_at = COALESCE(network_cut_at, now()) WHERE id = @id
RETURNING (network_cut_at < now())::boolean AS was_cut;

-- name: QuarantineIgloo :one
-- Ends a quarantine's steps (spec §15.2): legal hold on, the record of what
-- was done, and the status last. Only from a status that is not moving.
UPDATE igloos SET status = 'quarantined', status_at = now(), status_detail = 'Under review by IT', legal_hold = true, quarantine_json = @quarantine_json
WHERE id = @id AND status = @expected_status
RETURNING *;

-- name: ReleaseIgloo :execrows
-- Releases a quarantined igloo to saved, or to its archive when it has no
-- container (spec §15.2: never straight back to running). Its legal hold stays until it is removed,
-- and its network cut while an emergency stop holds it.
UPDATE igloos SET status = CASE WHEN archived_at IS NULL THEN 'saved' ELSE 'archived' END,
    status_at = now(), saved_at = now(), status_detail = '', quarantine_json = '{}', network_cut_at = CASE WHEN cut_by_stop(id) THEN network_cut_at END
WHERE id = @id AND status = 'quarantined';

-- name: SetQuarantineJSON :execrows
UPDATE igloos SET quarantine_json = @quarantine_json WHERE id = @id AND status = 'quarantined';

-- name: SetLegalHold :execrows
UPDATE igloos SET legal_hold = @legal_hold WHERE id = @id AND legal_hold <> @legal_hold;

-- name: Quarantined :many
-- Quarantined igloos, newest first, for the admin list.
SELECT i.id, i.name, i.owner_id, u.display_name AS owner_name, i.legal_hold, i.quarantine_json, i.status_at
FROM igloos i JOIN users u ON u.id = i.owner_id
WHERE i.status = 'quarantined' ORDER BY i.status_at DESC;

-- name: RotateAgentTokens :execrows
UPDATE igloos SET agent_token_hash = @token_hash, agent_control_sealed = @control_sealed, agent_rolled_back = false
WHERE id = @id AND agent_control_sealed = @was;

-- name: RevokeAgentToken :exec
UPDATE igloos SET agent_token_hash = @token_hash WHERE id = @id AND agent_token_hash IS NOT NULL;

-- name: IglooEventsAll :many
-- Every event of one igloo, oldest first, for a forensic bundle.
SELECT id, ts, kind, data_json FROM igloo_events WHERE igloo_id = @igloo_id ORDER BY id;

-- name: IglooOfAgent :one
-- The igloo whose agent calls from @ip with the token whose hash is
-- @token_hash (spec §12.3: the agent's bearer token on every call to Iglu).
SELECT id FROM igloos WHERE ip = @ip AND agent_token_hash = @token_hash;

-- name: SetIglooRuntimes :exec
-- The language versions an igloo was given, after a forced switch.
UPDATE igloos SET runtimes_json = @runtimes_json WHERE id = @id;

-- name: IglooApps :one
-- The apps an igloo's template ships and what its agent last applied
-- (spec §12.15).
SELECT coalesce(t.apps, '{vscode}')::text[] AS template_apps, i.apps_json, i.owner_id
FROM igloos i LEFT JOIN templates t ON t.id = i.template_id AND t.version = i.template_version
WHERE i.id = @id;

-- name: SetIglooApps :exec
UPDATE igloos SET apps_json = @apps_json WHERE id = @id;

-- name: PracticePoolUse :one
-- The cores and memory practice igloos hold now, other than self (spec
-- §29.3), once the pool is locked for the rest of the transaction.
WITH locked AS (SELECT pg_advisory_xact_lock(hashtextextended('igloos.practice_pool', 0)))
SELECT coalesce(sum((settings_json->>'igloos.cores')::int), 0)::int AS cores,
       coalesce(sum((settings_json->>'igloos.memory_mb')::int), 0)::int AS memory_mb
FROM igloos, locked
WHERE practice AND id IS DISTINCT FROM sqlc.narg(self)::uuid
  AND (status NOT IN ('stopped', 'saved', 'archived', 'error', 'deleting', 'quarantined') OR wait_action IS NOT NULL);

-- name: PracticeIglooOf :one
-- A person's practice igloo, if they have one that is not being deleted.
SELECT * FROM igloos WHERE owner_id = @owner_id AND practice AND status <> 'deleting' ORDER BY created_at DESC LIMIT 1;

-- name: ExpiredPracticeIgloos :many
-- Practice igloos made more than a day ago (spec §29.3).
SELECT id FROM igloos WHERE practice AND created_at < now() - interval '24 hours' AND status <> 'deleting' ORDER BY created_at LIMIT 50;

-- name: IglooIsPractice :one
SELECT practice FROM igloos WHERE id = @id;

-- name: IglooNodes :many
-- The nodes igloos have a container on.
SELECT DISTINCT node FROM igloos WHERE vmid IS NOT NULL AND node <> '' ORDER BY node;

-- name: RecordSavePoints :exec
-- What a node's igloos' save points take now (D-605); one it does not name
-- has none.
WITH sizes AS (
    SELECT unnest(@vmids::int[]) AS vmid, unnest(@bytes::bigint[]) AS bytes
), now_at AS (
    SELECT i.id, coalesce(s.bytes, 0) AS bytes FROM igloos i LEFT JOIN sizes s ON s.vmid = i.vmid WHERE i.node = @node
)
UPDATE igloos i SET save_points_bytes = n.bytes FROM now_at n WHERE i.id = n.id AND i.save_points_bytes <> n.bytes;
