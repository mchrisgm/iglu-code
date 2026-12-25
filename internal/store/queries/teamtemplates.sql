-- Team templates (spec §12.16).

-- name: InsertPublish :one
INSERT INTO template_publishes (requested_by, igloo_id, igloo_name, template_id, next_version, name, description, version_note, keep_work,
    owner_group_id, based_on_template_id, based_on_version, mode)
VALUES (@requested_by, @igloo_id, @igloo_name, @template_id, @next_version, @name, @description, @version_note, @keep_work,
    @owner_group_id, @based_on_template_id, @based_on_version, @mode)
RETURNING *;

-- name: InsertPublishGroups :exec
INSERT INTO template_publish_groups (publish_id, group_id) SELECT @publish_id, unnest(@group_ids::uuid[]);

-- name: LockTeamTemplates :exec
-- Serialises asking and publishing, so names, versions and limits hold when two
-- arrive together.
SELECT pg_advisory_xact_lock(hashtextextended('team_templates', 0));

-- name: Publish :one
SELECT sqlc.embed(p), u.display_name AS requested_by_name, coalesce(g.name, '')::text AS owner_group_name
FROM template_publishes p JOIN users u ON u.id = p.requested_by LEFT JOIN groups g ON g.id = p.owner_group_id
WHERE p.id = @id;

-- name: Publishes :many
-- Newest first: a person's own and those waiting for the owners of groups they
-- own, or for anyone with @waiting.
SELECT sqlc.embed(p), u.display_name AS requested_by_name, coalesce(g.name, '')::text AS owner_group_name
FROM template_publishes p JOIN users u ON u.id = p.requested_by LEFT JOIN groups g ON g.id = p.owner_group_id
WHERE p.requested_by = @person
   OR p.status = 'waiting' AND (@waiting::boolean OR EXISTS (SELECT 1 FROM template_publish_groups t JOIN group_owners o ON o.group_id = t.group_id
                                                             WHERE t.publish_id = p.id AND o.user_id = @person))
ORDER BY p.created_at DESC, p.id LIMIT 200;

-- name: PublishGroups :many
-- The groups of some publishes, how each answered, and who owns them.
SELECT t.publish_id, t.group_id, g.name, t.decision, t.decided_by, coalesce(u.display_name, '')::text AS decided_by_name, t.decided_at, t.reason,
       (SELECT coalesce(array_agg(o.user_id ORDER BY o.user_id), '{}') FROM group_owners o JOIN users ou ON ou.id = o.user_id
        WHERE o.group_id = t.group_id AND ou.status = 'active')::uuid[] AS owners
FROM template_publish_groups t JOIN groups g ON g.id = t.group_id LEFT JOIN users u ON u.id = t.decided_by
WHERE t.publish_id = ANY(@publishes::uuid[]) ORDER BY t.publish_id, lower(g.name), g.id;

-- name: DecidePublish :execrows
-- An owner's answer for a group that has none yet.
UPDATE template_publish_groups t SET decision = @decision, decided_by = @decided_by, decided_at = now(), reason = @reason
FROM template_publishes p
WHERE p.id = t.publish_id AND p.status = 'waiting' AND t.publish_id = @publish_id AND t.group_id = ANY(@group_ids::uuid[]) AND t.decision = '';

-- name: OpenPublishesOf :many
-- What is being made, or waits for an answer, from an igloo.
SELECT * FROM template_publishes WHERE igloo_id = @igloo_id AND ended_at IS NULL FOR UPDATE;

-- name: LockPublish :one
SELECT * FROM template_publishes WHERE id = @id FOR UPDATE;

-- name: PublishesToDo :many
-- The publishes to work on, oldest first.
SELECT * FROM template_publishes WHERE status IN ('queued', 'copying', 'cleaning', 'packing', 'scanning') ORDER BY created_at, id;

-- name: BeginPublish :one
UPDATE template_publishes SET tries = tries + 1 WHERE id = @id RETURNING tries;

-- name: MovePublish :execrows
-- Moves an unfinished publishing on, unless it was withdrawn meanwhile.
UPDATE template_publishes SET status = @status, detail = @detail, status_at = now(),
    ended_at = CASE WHEN @status IN ('published', 'denied', 'withdrawn', 'failed') THEN now() END
WHERE id = @id AND ended_at IS NULL;

-- name: HoldPublishCopy :execrows
UPDATE template_publishes SET copy_vmid = @vmid::int WHERE id = @id AND copy_vmid IS NULL;

-- name: SetPublishNode :exec
UPDATE template_publishes SET node = @node WHERE id = @id;

-- name: SetPublishAddress :execrows
UPDATE template_publishes SET ip = @ip, mac = @mac WHERE id = @id AND ip IS NULL;

-- name: PublishBooted :exec
UPDATE template_publishes SET booted_at = now() WHERE id = @id;

-- name: PublishEnrolCandidate :one
-- The copy that may enrol from an address and MAC, and whether the key is that
-- of the template build it names, as for a restore drill. Locked, so one
-- enrolment wins.
SELECT p.id, p.booted_at,
       EXISTS (SELECT 1 FROM templates t WHERE t.build_id = @build_id::text AND t.enrol_key_hash = @key_hash::bytea) AS key_ok
FROM template_publishes p
WHERE p.ip = @ip AND p.mac = @mac AND p.status = 'cleaning' AND p.booted_at IS NOT NULL AND p.control_sealed IS NULL
FOR UPDATE OF p;

-- name: EnrolPublish :exec
UPDATE template_publishes SET cert_fingerprint = @cert_fingerprint, control_sealed = @control_sealed WHERE id = @id;

-- name: SetPublishCleaned :exec
-- The copy of a Windows igloo says itself what is in it.
UPDATE template_publishes SET clean_json = @clean_json, enrol_key_hash = @enrol_key_hash,
    manifest_json = sqlc.narg(manifest_json), sbom_json = sqlc.narg(sbom_json) WHERE id = @id;

-- name: ForgetPublishCopy :exec
UPDATE template_publishes SET copy_vmid = NULL, node = '', ip = NULL, mac = NULL, booted_at = NULL, cert_fingerprint = '', control_sealed = NULL WHERE id = @id;

-- name: HoldPublishTemplate :execrows
UPDATE template_publishes SET template_vmid = @vmid::int, disk_gb = @disk_gb WHERE id = @id AND template_vmid IS NULL;

-- name: ForgetPublishTemplate :exec
UPDATE template_publishes SET template_vmid = NULL WHERE id = @id;

-- name: SetPublishScan :exec
UPDATE template_publishes SET manifest_json = sqlc.narg(manifest_json), sbom_json = sqlc.narg(sbom_json),
    vuln_summary_json = sqlc.narg(vuln_summary_json), scan_problem = @scan_problem, scanned_at = now() WHERE id = @id;

-- name: PublishLeftovers :many
-- Publishes with a container that nothing needs while nobody works on one: a
-- copy, and what did not become a template, because its publishing was cut short
-- or ended otherwise.
SELECT * FROM template_publishes
WHERE copy_vmid IS NOT NULL OR template_vmid IS NOT NULL AND status NOT IN ('scanning', 'waiting', 'published') ORDER BY created_at;

-- name: UnansweredPublishes :many
SELECT id FROM template_publishes WHERE status = 'waiting' AND status_at < @before ORDER BY status_at;

-- name: ForgetPublishes :exec
-- Those that came to nothing go after a while; the published ones stay with
-- their template.
DELETE FROM template_publishes WHERE status IN ('denied', 'withdrawn', 'failed') AND ended_at < @before AND copy_vmid IS NULL AND template_vmid IS NULL;

-- name: InsertTeamTemplate :exec
-- A publishing becomes a version of its template.
INSERT INTO templates (id, version, name, description, flavour, vmid, build_id, enrol_key_hash, agent_version, package_manifest_json,
    sbom_ref, sbom_json, vuln_summary_json, scanned_at, apps, node_labels, min_role,
    scope, owner_group_id, author_id, author_groups, based_on_template_id, based_on_version, version_note, disk_gb, gpu_driver, kind)
SELECT p.template_id, @version, coalesce((SELECT o.name FROM templates o WHERE o.id = p.template_id AND o.deleted_at IS NULL LIMIT 1), p.name), p.description, b.flavour, p.template_vmid, p.id::text, p.enrol_key_hash, b.agent_version, coalesce(p.manifest_json, b.package_manifest_json),
    @sbom_ref, @sbom_json, coalesce(p.vuln_summary_json, '{}'), CASE WHEN p.vuln_summary_json IS NOT NULL THEN p.scanned_at END, b.apps, b.node_labels, b.min_role,
    'team', p.owner_group_id, p.requested_by, @author_groups::uuid[], p.based_on_template_id, p.based_on_version, p.version_note, p.disk_gb, b.gpu_driver, b.kind
FROM template_publishes p JOIN templates b ON b.id = p.based_on_template_id AND b.version = p.based_on_version
WHERE p.id = @id;

-- name: NextTeamTemplateVersion :one
-- Versions count up from 1; a deleted one keeps its number.
SELECT (count(*) + 1)::int AS version FROM templates WHERE id = @id;

-- name: TeamTemplateNameTaken :one
-- Whether a group has a team template of this name, or is getting one.
SELECT EXISTS (SELECT 1 FROM templates t WHERE t.scope = 'team' AND t.deleted_at IS NULL AND t.owner_group_id = @group_id AND lower(t.name) = lower(@name) AND t.id <> @other::text)
    OR EXISTS (SELECT 1 FROM template_publishes p WHERE p.ended_at IS NULL AND NOT p.next_version AND p.owner_group_id = @group_id AND lower(p.name) = lower(@name)) AS taken;

-- name: TemplateIDUsed :one
-- Whether a template has or had this id, or was to get it.
SELECT EXISTS (SELECT 1 FROM templates WHERE id = @id::text) OR EXISTS (SELECT 1 FROM template_publishes WHERE template_id = @id::text) AS used;

-- name: ShareableGroups :many
-- Those of some groups that a team template can be shared with: all but the
-- built-in ones.
SELECT id, name FROM groups WHERE id = ANY(@ids::uuid[]) AND NOT is_builtin ORDER BY lower(name);

-- name: TemplateBase :one
-- What a template version is made from: itself, or the official version that a
-- team template came from, and whether either is blocked.
SELECT t.id, t.version, t.name, 'blocked' IN (t.status, x.status) AS blocked, t.status, t.package_manifest_json, t.kind FROM templates t
JOIN templates x ON (t.id, t.version) = CASE x.scope WHEN 'team' THEN (x.based_on_template_id, x.based_on_version) ELSE (x.id, x.version) END
WHERE x.id = @id AND x.version = @version;

-- name: SetPublishVersion :exec
UPDATE template_publishes SET version = @version WHERE id = @id;

-- name: ShareTeamTemplate :exec
-- A new template's groups. A next version leaves them as they are by now.
INSERT INTO team_template_groups (template_id, group_id)
SELECT p.template_id, t.group_id FROM template_publishes p JOIN template_publish_groups t ON t.publish_id = p.id WHERE p.id = @id AND NOT p.next_version
ON CONFLICT DO NOTHING;

-- name: TeamTemplateVersions :many
-- Every version of every team template that is not deleted, newest first.
SELECT t.id, t.version, t.name, t.description, t.flavour, t.status, t.vmid, t.built_at, t.agent_version, t.blocked_at, t.scanned_at, t.vuln_summary_json,
       t.owner_group_id, coalesce(g.name, '')::text AS owner_group_name, t.author_id, coalesce(u.display_name, '')::text AS author_name, t.author_groups,
       t.based_on_template_id, t.based_on_version, coalesce(b.name, t.based_on_template_id)::text AS based_on_name, t.version_note, t.status_note, t.disk_gb, t.apps,
       coalesce(b.status = 'blocked', false)::boolean AS base_blocked,
       (SELECT coalesce(array_agg(o.user_id ORDER BY o.user_id), '{}') FROM group_owners o JOIN users ou ON ou.id = o.user_id
        WHERE o.group_id = t.owner_group_id AND ou.status = 'active')::uuid[] AS owners,
       (SELECT count(*) FROM igloos i WHERE i.template_id = t.id AND i.template_version = t.version) AS igloos
FROM templates t LEFT JOIN groups g ON g.id = t.owner_group_id LEFT JOIN users u ON u.id = t.author_id
LEFT JOIN templates b ON b.id = t.based_on_template_id AND b.version = t.based_on_version
WHERE t.scope = 'team' AND t.deleted_at IS NULL
ORDER BY t.id, t.built_at DESC, t.version DESC;

-- name: TeamTemplateGroups :many
SELECT t.template_id, t.group_id, g.name FROM team_template_groups t JOIN groups g ON g.id = t.group_id ORDER BY t.template_id, lower(g.name), g.id;

-- name: TeamTemplateAccess :many
-- The groups each team template is shared with, and where it was made: the group
-- it belongs to and those that any of its authors was in.
SELECT t.id, (SELECT coalesce(array_agg(g.group_id), '{}') FROM team_template_groups g WHERE g.template_id = t.id)::uuid[] AS shared_with,
       (SELECT coalesce(array_agg(DISTINCT m.id), '{}') FROM templates v CROSS JOIN LATERAL unnest(v.author_groups || v.owner_group_id) m (id)
        WHERE v.id = t.id AND m.id IS NOT NULL)::uuid[] AS made_in
FROM (SELECT DISTINCT id FROM templates WHERE scope = 'team' AND deleted_at IS NULL) t;

-- name: BaseTemplates :many
-- The official templates that the versions of a team template came from.
SELECT DISTINCT based_on_template_id FROM templates WHERE id = @id AND scope = 'team';

-- name: SetTeamTemplateDetails :execrows
UPDATE templates SET name = @name, description = @description WHERE id = @id AND scope = 'team' AND deleted_at IS NULL;

-- name: UnshareTeamTemplate :exec
-- Leaves a team template with these groups; owners add none (spec §12.16).
DELETE FROM team_template_groups WHERE template_id = @template_id AND NOT group_id = ANY(@group_ids::uuid[]);

-- name: DeleteTeamTemplate :execrows
-- One version, or every version with none given.
UPDATE templates SET deleted_at = now(), status = CASE WHEN status = 'current' THEN 'deprecated' ELSE status END, status_note = ''
WHERE id = @id AND (@version::text = '' OR version = @version) AND scope = 'team' AND deleted_at IS NULL;

-- name: DeletedTemplateContainers :many
-- Those of deleted versions that no igloo is being made from any more.
SELECT t.id, t.version, t.vmid FROM templates t
WHERE t.scope = 'team' AND t.deleted_at IS NOT NULL AND t.container_gone_at IS NULL
  AND NOT EXISTS (SELECT 1 FROM igloos i WHERE i.template_id = t.id AND i.template_version = t.version AND i.status IN ('waiting', 'queued', 'creating'))
ORDER BY t.deleted_at;

-- name: TemplateContainerGone :exec
UPDATE templates SET container_gone_at = now() WHERE id = @id AND version = @version;

-- name: DeprecateDerived :many
-- The current versions of team templates that came from an official version,
-- once that is blocked (spec §12.16).
UPDATE templates SET status = 'deprecated', status_note = @note
WHERE scope = 'team' AND status = 'current' AND deleted_at IS NULL AND based_on_template_id = @template_id AND based_on_version = @version
RETURNING id, version;

-- name: TeamTemplateCounts :one
-- How many team templates count for a person: those they published a version of,
-- and new ones they are publishing.
SELECT ((SELECT count(DISTINCT t.id) FROM templates t WHERE t.scope = 'team' AND t.deleted_at IS NULL AND t.author_id = @person)
      + (SELECT count(*) FROM template_publishes p WHERE p.requested_by = @person AND NOT p.next_version AND p.ended_at IS NULL))::int AS n;

-- name: GroupTeamTemplates :one
-- How many team templates count for a group and those below it (spec §5.8).
WITH RECURSIVE below (group_id, depth) AS (
    SELECT @group_id::uuid, 0
    UNION
    SELECT p.group_id, b.depth + 1 FROM below b JOIN group_parents p ON p.parent_group_id = b.group_id WHERE b.depth < 10
)
SELECT ((SELECT count(DISTINCT t.id) FROM templates t WHERE t.scope = 'team' AND t.deleted_at IS NULL AND t.owner_group_id IN (SELECT group_id FROM below))
      + (SELECT count(*) FROM template_publishes p WHERE NOT p.next_version AND p.ended_at IS NULL AND p.owner_group_id IN (SELECT group_id FROM below)))::int AS n;

-- name: TeamTemplateRescans :many
-- Team template versions that are due for their nightly scan, longest ago first.
-- A node looks the list of the parts of a Windows one up, not its disk.
SELECT id, version, vmid, kind, CASE kind WHEN 'vm_windows' THEN sbom_json END::jsonb AS parts_json FROM templates
WHERE scope = 'team' AND deleted_at IS NULL AND status <> 'blocked' AND coalesce(rescanned_at, built_at) < @before
ORDER BY coalesce(rescanned_at, built_at) LIMIT @most;

-- name: TeamTemplateRescanned :exec
-- Tried, whether it worked or not, so that one that fails holds up no other.
UPDATE templates SET rescanned_at = now() WHERE id = @id AND version = @version;
