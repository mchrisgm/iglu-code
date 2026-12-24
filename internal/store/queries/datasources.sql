-- name: DataSources :many
SELECT * FROM data_sources ORDER BY lower(name);

-- name: DataSource :one
SELECT * FROM data_sources WHERE slug = @slug;

-- name: InsertDataSource :one
INSERT INTO data_sources (slug, name, description, type, owner_user_ids, steward_group_id, environment, classification,
    config_json, auth_modes_allowed, secret_refs_json, discoverable, barrier_side, tags, docs_url, review_due_at,
    owner_can_grant_directly, enabled)
VALUES (@slug, @name, @description, @type, @owner_user_ids, sqlc.narg(steward_group_id), @environment, @classification,
    @config_json, @auth_modes_allowed, @secret_refs_json, @discoverable, @barrier_side, @tags, @docs_url, sqlc.narg(review_due_at),
    @owner_can_grant_directly, @enabled)
RETURNING slug;

-- name: UpdateDataSource :one
-- Changes a source only at the version the caller read. The slug and type
-- stay: igloos, rules and paths name the slug, and the config belongs to the type.
UPDATE data_sources SET name = @name, description = @description, owner_user_ids = @owner_user_ids,
    steward_group_id = sqlc.narg(steward_group_id), environment = @environment, classification = @classification,
    config_json = @config_json, auth_modes_allowed = @auth_modes_allowed, secret_refs_json = @secret_refs_json,
    discoverable = @discoverable, barrier_side = @barrier_side, tags = @tags, docs_url = @docs_url,
    review_due_at = sqlc.narg(review_due_at), owner_can_grant_directly = @owner_can_grant_directly, enabled = @enabled,
    version = version + 1, updated_at = now()
WHERE slug = @slug AND version = @version
RETURNING slug;

-- name: DataSourceInUse :one
-- Whether someone can still reach the source, or is asking to.
SELECT EXISTS (SELECT 1 FROM data_sources s WHERE s.slug = @slug AND (
    EXISTS (SELECT 1 FROM data_attachments a WHERE a.source_id = s.id)
    OR EXISTS (SELECT 1 FROM data_access_grants g WHERE g.source_id = s.id AND g.revoked_at IS NULL AND g.expires_at > now())
    OR EXISTS (SELECT 1 FROM data_access_requests r WHERE r.source_id = s.id AND r.status = 'pending')));

-- name: DeleteDataSource :execrows
DELETE FROM data_sources WHERE slug = @slug;

-- name: ActiveUsersAmong :many
SELECT id FROM users WHERE id = ANY(@ids::uuid[]) AND status = 'active';

-- name: DataSourcesByID :many
SELECT * FROM data_sources WHERE id = ANY(@ids::uuid[]);

-- name: PeopleNamed :many
-- Names and managers of people, for a source's owners and a request's deciders.
SELECT id, display_name, manager_user_id FROM users WHERE id = ANY(@ids::uuid[]);

-- name: InsertDataRequest :one
INSERT INTO data_access_requests (user_id, source_id, mode, auth_mode, subpaths, justification, days, igloo_ids, approval, manager_id, rule_ref)
VALUES (@user_id, @source_id, @mode, @auth_mode, @subpaths, @justification, @days, @igloo_ids, @approval, sqlc.narg(manager_id), @rule_ref)
RETURNING *;

-- name: DataRequest :one
SELECT * FROM data_access_requests WHERE id = @id;

-- name: LockDataRequest :one
SELECT * FROM data_access_requests WHERE id = @id FOR UPDATE;

-- name: DataRequestsOf :many
SELECT * FROM data_access_requests WHERE user_id = @user_id ORDER BY created_at DESC LIMIT 100;

-- name: DataRequestsToDecide :many
-- Open requests the person may decide: as an owner of the source, or as the
-- requester's manager, and not yet decided in that role.
SELECT r.* FROM data_access_requests r JOIN data_sources s ON s.id = r.source_id
WHERE r.status = 'pending' AND r.user_id <> @person::uuid
  AND ((@person::uuid = ANY(s.owner_user_ids) AND r.owner_decided_by IS NULL)
    OR (r.manager_id = @person::uuid AND r.manager_decided_by IS NULL))
ORDER BY r.created_at;

-- name: DecideDataRequest :one
UPDATE data_access_requests SET status = @status, owner_decided_by = sqlc.narg(owner_decided_by),
    manager_decided_by = sqlc.narg(manager_decided_by), decided_at = sqlc.narg(decided_at), note = @note
WHERE id = @id RETURNING *;

-- name: InsertDataGrant :one
INSERT INTO data_access_grants (user_id, source_id, mode, auth_mode, subpaths, approved_by, approved_at, expires_at, request_id, rule_ref)
VALUES (@user_id, @source_id, @mode, @auth_mode, @subpaths, @approved_by, @approved_at, @expires_at, sqlc.narg(request_id), sqlc.narg(rule_ref))
RETURNING *;

-- name: DataGrantsOf :many
-- A person's grants in force.
SELECT * FROM data_access_grants WHERE user_id = @user_id AND revoked_at IS NULL AND expires_at > now() ORDER BY approved_at;

-- name: DataGrantsOn :many
-- The grants in force on a source.
SELECT * FROM data_access_grants WHERE source_id = @source_id AND revoked_at IS NULL AND expires_at > now() ORDER BY approved_at;

-- name: RevokeDataGrant :one
UPDATE data_access_grants SET revoked_at = now(), revoked_by = @revoked_by
WHERE id = @id AND source_id = @source_id AND revoked_at IS NULL AND expires_at > now()
RETURNING *;

-- name: InGroup :one
-- Whether person is in group, directly, through a group below it or a linked one.
SELECT EXISTS (SELECT 1 FROM member_groups_of(sqlc.arg(person)::uuid) AS g WHERE g = sqlc.arg(group_id)::uuid);

-- name: UpsertDataAttachment :one
INSERT INTO data_attachments (igloo_id, source_id, mode, auth_mode, grant_id, rule_ref)
VALUES (@igloo_id, @source_id, @mode, @auth_mode, sqlc.narg(grant_id), sqlc.narg(rule_ref))
ON CONFLICT (igloo_id, source_id) DO UPDATE SET mode = excluded.mode, auth_mode = excluded.auth_mode, grant_id = excluded.grant_id,
    rule_ref = excluded.rule_ref, status = 'attached', status_reason = '', attached_at = now()
RETURNING *;

-- name: DeleteDataAttachment :execrows
DELETE FROM data_attachments WHERE igloo_id = @igloo_id AND source_id = @source_id;

-- name: DataAttachmentsOf :many
SELECT * FROM data_attachments WHERE igloo_id = @igloo_id ORDER BY attached_at;

-- name: AttachedElsewhere :one
-- How many of owner's other igloos have the source attached.
SELECT count(*)::int FROM data_attachments a JOIN igloos i ON i.id = a.igloo_id
WHERE a.source_id = @source_id AND i.owner_id = @owner_id AND a.igloo_id <> @igloo_id;

-- name: OpenDataRequestsFor :many
-- The person's open requests that name the igloo.
SELECT * FROM data_access_requests WHERE user_id = @user_id AND status = 'pending' AND @igloo_id::uuid = ANY(igloo_ids) ORDER BY created_at;

-- name: SetDataAttachmentStatus :exec
-- The reconcile loop's verdict on one attachment (spec §8.4).
UPDATE data_attachments SET status = @status, status_reason = @status_reason WHERE igloo_id = @igloo_id AND source_id = @source_id;

-- name: DataCredentialsOf :many
-- A person's data credentials, without the secrets (spec §8.2). One kept for
-- a session only is there while that session is.
SELECT c.source_id, s.slug, c.username, c.updated_at, true AS remember
FROM data_credentials c JOIN data_sources s ON s.id = c.source_id
WHERE c.user_id = @user_id
UNION ALL
SELECT c.source_id, s.slug, c.username, c.updated_at, false
FROM data_session_credentials c JOIN data_sources s ON s.id = c.source_id
    JOIN sessions x ON x.id_hash = c.session_hash AND x.expires_at > now()
WHERE c.user_id = @user_id
ORDER BY slug;

-- name: DataCredential :one
-- Put keeps at most one of the two for a person and source.
SELECT c.username, c.secret_enc, c.updated_at, true AS remember
FROM data_credentials c WHERE c.user_id = @user_id AND c.source_id = @source_id
UNION ALL
SELECT c.username, c.secret_enc, c.updated_at, false
FROM data_session_credentials c JOIN sessions x ON x.id_hash = c.session_hash AND x.expires_at > now()
WHERE c.user_id = @user_id AND c.source_id = @source_id
LIMIT 1;

-- name: PutDataCredential :one
-- Stores it for later sessions, in place of one kept for a session only.
WITH gone AS (DELETE FROM data_session_credentials k WHERE k.user_id = @user_id AND k.source_id = @source_id)
INSERT INTO data_credentials (user_id, source_id, username, secret_enc, updated_at)
VALUES (@user_id, @source_id, @username, @secret_enc, now())
ON CONFLICT (user_id, source_id) DO UPDATE SET username = EXCLUDED.username, secret_enc = EXCLUDED.secret_enc, updated_at = now()
RETURNING updated_at;

-- name: PutDataSessionCredential :one
-- Keeps it for one session only, in place of a stored one.
WITH gone AS (DELETE FROM data_credentials d WHERE d.user_id = @user_id AND d.source_id = @source_id)
INSERT INTO data_session_credentials (user_id, source_id, session_hash, username, secret_enc, updated_at)
VALUES (@user_id, @source_id, @session_hash, @username, @secret_enc, now())
ON CONFLICT (user_id, source_id) DO UPDATE SET session_hash = EXCLUDED.session_hash, username = EXCLUDED.username, secret_enc = EXCLUDED.secret_enc, updated_at = now()
RETURNING updated_at;

-- name: DeleteDataCredential :one
-- How many were removed, stored or kept for a session.
WITH stored AS (DELETE FROM data_credentials d WHERE d.user_id = @user_id AND d.source_id = @source_id RETURNING 1),
kept AS (DELETE FROM data_session_credentials k WHERE k.user_id = @user_id AND k.source_id = @source_id RETURNING 1)
SELECT ((SELECT count(*) FROM stored) + (SELECT count(*) FROM kept))::int;

-- name: DataIssuesSince :one
-- How many credentials the broker gave the igloo since @since.
SELECT count(*)::int FROM data_credential_issues WHERE igloo_id = @igloo_id AND issued_at > @since;

-- name: InsertDataIssue :exec
INSERT INTO data_credential_issues (igloo_id, source_id, user_id, auth_mode, purpose) VALUES (@igloo_id, @source_id, @user_id, @auth_mode, @purpose);

-- name: UserPrincipalName :one
-- The name an S3 role session carries: the sign-in name at the company sign-in, else the
-- address, as UserPrincipalNames.
SELECT coalesce((SELECT i.login FROM identities i WHERE i.user_id = u.id AND i.provider = (SELECT company_provider()) ORDER BY i.linked_at LIMIT 1),
                nullif(u.email, ''), u.id::text)::text AS upn
FROM users u WHERE u.id = $1;

-- name: AddDataUsage :exec
-- Adds counts to each (igloo, source, hour); the source is named by slug, and
-- one no longer in the catalogue is skipped. Keys are unique in one call.
INSERT INTO data_usage (igloo_id, user_id, source_id, hour, connections, bytes_up, bytes_down)
SELECT u.igloo_id, u.user_id, s.id, u.hour, u.connections, u.bytes_up, u.bytes_down
FROM (SELECT unnest(@igloo_ids::uuid[]) AS igloo_id, unnest(@user_ids::uuid[]) AS user_id, unnest(@slugs::text[]) AS slug,
    unnest(@hours::timestamptz[]) AS hour, unnest(@connections::bigint[]) AS connections,
    unnest(@bytes_up::bigint[]) AS bytes_up, unnest(@bytes_down::bigint[]) AS bytes_down) u
JOIN data_sources s ON s.slug = u.slug
ON CONFLICT (igloo_id, source_id, hour) DO UPDATE SET
    connections = data_usage.connections + excluded.connections,
    bytes_up = data_usage.bytes_up + excluded.bytes_up,
    bytes_down = data_usage.bytes_down + excluded.bytes_down,
    updated_at = now();

-- name: DataHolderFacts :many
-- Per source and person, for Who has access and the report: the igloos it is
-- attached to now, the last credential issued and the bytes since @since.
SELECT x.source_id, x.user_id,
    coalesce(array_agg(DISTINCT x.igloo_id) FILTER (WHERE x.igloo_id IS NOT NULL), '{}')::uuid[] AS igloos,
    max(x.issued_at)::timestamptz AS last_issued,
    coalesce(sum(x.bytes), 0)::bigint AS bytes
FROM (
    SELECT a.source_id, i.owner_id AS user_id, a.igloo_id, NULL::timestamptz AS issued_at, 0::bigint AS bytes
    FROM data_attachments a JOIN igloos i ON i.id = a.igloo_id
    WHERE a.source_id = ANY(@source_ids::uuid[]) AND a.status = 'attached'
    UNION ALL
    SELECT source_id, user_id, NULL, max(issued_at), 0
    FROM data_credential_issues WHERE source_id = ANY(@source_ids::uuid[]) GROUP BY source_id, user_id
    UNION ALL
    SELECT source_id, user_id, NULL, NULL, sum(bytes_up + bytes_down)::bigint
    FROM data_usage WHERE source_id = ANY(@source_ids::uuid[]) AND hour >= @since GROUP BY source_id, user_id
) x
GROUP BY x.source_id, x.user_id;

-- name: DataFlowReads :many
-- The gateways' data counters as last read (spec §8.7).
SELECT node, igloo_ip, target_ip, port, connections, bytes_up, bytes_down FROM data_flow_reads;

-- name: DeleteDataFlowReads :exec
-- Forgets what was read on these nodes, before AddDataFlowReads puts what
-- they answer now. A node not read this pass keeps its counters, for when
-- an igloo runs there again, until no igloo is left on it.
DELETE FROM data_flow_reads WHERE node = ANY(@nodes::text[]) OR node NOT IN (SELECT i.node FROM igloos i);

-- name: AddDataFlowReads :exec
-- Keys are unique in one call.
INSERT INTO data_flow_reads (node, igloo_ip, target_ip, port, connections, bytes_up, bytes_down)
SELECT unnest(@nodes::text[]), unnest(@igloo_ips::inet[]), unnest(@target_ips::inet[]), unnest(@ports::int[]),
       unnest(@connections::bigint[]), unnest(@bytes_up::bigint[]), unnest(@bytes_down::bigint[]);

-- name: DataAttachedPeople :many
-- Who has an igloo with the source attached, running or not.
SELECT DISTINCT i.owner_id FROM data_attachments a JOIN igloos i ON i.id = a.igloo_id
JOIN data_sources s ON s.id = a.source_id WHERE s.slug = @slug;

-- name: MemberGroupNames :many
-- The groups a person is in, for who decides their data request.
SELECT name FROM groups WHERE id IN (SELECT member_groups_of(sqlc.arg(person)::uuid)) ORDER BY lower(name);

-- name: TemplateKinds :many
-- What the template's igloos are: one kind, or none when there is no such
-- template.
SELECT DISTINCT kind FROM templates WHERE id = @id;

-- name: IglooHadAdmin :one
-- Whether the user of a virtual machine was an administrator of it before.
SELECT had_admin FROM igloos WHERE id = @id;
