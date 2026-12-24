-- name: LockSCIM :exec
-- One change of the directory at a time, on every server.
SELECT pg_advisory_xact_lock(@key::bigint);

-- name: SCIMTokensInForce :many
-- The tokens that open /scim/v2 while issuer is the provider that is set.
SELECT id, hash, label, addresses FROM scim_tokens
WHERE revoked_at IS NULL AND expires_at > @now AND issuer = @issuer;

-- name: ListSCIMTokens :many
-- Every token that was not revoked, newest first.
SELECT t.id, t.label, t.addresses, t.created_at, t.expires_at, t.last_used_at, coalesce(u.display_name, '')::text AS created_by
FROM scim_tokens t LEFT JOIN users u ON u.id = t.created_by
WHERE t.revoked_at IS NULL AND t.issuer = @issuer
ORDER BY t.created_at DESC, t.id;

-- name: AddSCIMToken :one
INSERT INTO scim_tokens (hash, issuer, label, addresses, created_by, created_at, expires_at)
VALUES (@hash, @issuer, @label, @addresses, @created_by, @created_at, @expires_at)
RETURNING id;

-- name: RevokeSCIMToken :one
UPDATE scim_tokens SET revoked_at = @now WHERE id = @id AND revoked_at IS NULL RETURNING label;

-- name: UseSCIMToken :exec
-- Written once a minute at most: a sync sends thousands of requests.
UPDATE scim_tokens SET last_used_at = @now
WHERE id = @id AND (last_used_at IS NULL OR last_used_at < @unless_since);

-- name: SCIMHealth :one
SELECT (SELECT max(t.last_used_at) FROM scim_tokens t WHERE t.issuer = @issuer)::timestamptz AS last_request_at,
       (SELECT min(v.created_at) FROM scim_tokens v WHERE v.issuer = @issuer AND v.revoked_at IS NULL AND v.expires_at > @now)::timestamptz AS token_since,
       (SELECT count(*) FROM scim_people WHERE deleted_at IS NULL AND active) AS people,
       (SELECT count(*) FROM scim_people WHERE deleted_at IS NULL AND NOT active) AS inactive,
       (SELECT count(*) FROM scim_people WHERE deleted_at IS NULL AND subject IS NOT NULL) AS bound,
       (SELECT count(*) FROM scim_groups) AS groups;

-- name: SCIMElsewhere :one
-- How many tokens there are for another provider than issuer, and how many
-- people and groups. Every record came with a token of the same provider.
SELECT (SELECT count(*) FROM scim_tokens t WHERE t.issuer <> @issuer) AS tokens,
       ((SELECT count(*) FROM scim_people) + (SELECT count(*) FROM scim_groups))::bigint AS records;

-- name: DeleteSCIMPeople :exec
DELETE FROM scim_people;

-- name: DeleteSCIMGroups :exec
DELETE FROM scim_groups;

-- name: DeleteSCIMErrors :exec
DELETE FROM scim_errors;

-- name: DeleteSCIMTokens :exec
DELETE FROM scim_tokens;

-- name: AddSCIMError :exec
INSERT INTO scim_errors (what, last_at) VALUES (@what, @now)
ON CONFLICT (what) DO UPDATE SET times = scim_errors.times + 1, last_at = excluded.last_at;

-- name: TrimSCIMErrors :exec
DELETE FROM scim_errors WHERE what NOT IN (SELECT e.what FROM scim_errors e ORDER BY e.last_at DESC, e.what LIMIT 10);

-- name: ListSCIMErrors :many
SELECT * FROM scim_errors ORDER BY last_at DESC, what LIMIT 10;

-- name: SCIMPerson :one
SELECT * FROM scim_people WHERE id = $1 AND deleted_at IS NULL;

-- name: SCIMPeople :many
-- A page of the records, always in the same order. An empty filter lets all through.
SELECT * FROM scim_people
WHERE deleted_at IS NULL
  AND (@user_name::text = '' OR lower(user_name) = lower(@user_name))
  AND (@external_id::text = '' OR external_id = @external_id)
  AND (@email::text = '' OR lower(email) = lower(@email))
ORDER BY created_at, id LIMIT @count OFFSET @skip;

-- name: CountSCIMPeople :one
SELECT count(*) FROM scim_people
WHERE deleted_at IS NULL
  AND (@user_name::text = '' OR lower(user_name) = lower(@user_name))
  AND (@external_id::text = '' OR external_id = @external_id)
  AND (@email::text = '' OR lower(email) = lower(@email));

-- name: DeletedSCIMPerson :one
-- The record the provider deleted last under this ID of its own.
SELECT id FROM scim_people WHERE deleted_at IS NOT NULL AND external_id = @external_id AND external_id <> ''
ORDER BY deleted_at DESC LIMIT 1;

-- name: AddSCIMPerson :one
INSERT INTO scim_people (user_name, created_at, changed_at) VALUES (@user_name, @now, @now) RETURNING id;

-- name: SetSCIMPerson :one
UPDATE scim_people
SET external_id = @external_id, user_name = @user_name, display_name = @display_name, given_name = @given_name, family_name = @family_name,
    email = @email, job_title = @job_title, user_type = @user_type, department = @department, cost_centre = @cost_centre, manager = @manager,
    active = @active, changed_at = @now, deleted_at = NULL
WHERE id = @id
RETURNING *;

-- name: DeleteSCIMPerson :exec
-- The record stays for a while, without its groups.
WITH gone AS (DELETE FROM scim_group_members WHERE person_id = @id)
UPDATE scim_people SET deleted_at = @now, changed_at = @now WHERE id = @id;

-- name: PurgeSCIMPeople :execrows
DELETE FROM scim_people WHERE deleted_at < @before;

-- name: SCIMGroup :one
SELECT * FROM scim_groups WHERE id = $1;

-- name: SCIMGroups :many
SELECT * FROM scim_groups
WHERE (@display_name::text = '' OR lower(display_name) = lower(@display_name)) AND (@external_id::text = '' OR external_id = @external_id)
ORDER BY created_at, id LIMIT @count OFFSET @skip;

-- name: CountSCIMGroups :one
SELECT count(*) FROM scim_groups
WHERE (@display_name::text = '' OR lower(display_name) = lower(@display_name)) AND (@external_id::text = '' OR external_id = @external_id);

-- name: SearchSCIMGroups :many
-- For the pickers: the groups with this text in their name, and how many people are in each.
SELECT g.id, g.display_name, (SELECT count(*) FROM scim_group_members m WHERE m.group_id = g.id) AS members
FROM scim_groups g
WHERE strpos(lower(g.display_name), lower(@text::text)) > 0
ORDER BY lower(g.display_name), g.id LIMIT @count;

-- name: AddSCIMGroup :one
INSERT INTO scim_groups (external_id, display_name, created_at, changed_at) VALUES (@external_id, @display_name, @now, @now) RETURNING *;

-- name: SetSCIMGroup :one
UPDATE scim_groups SET external_id = @external_id, display_name = @display_name, changed_at = @now WHERE id = @id RETURNING *;

-- name: DeleteSCIMGroup :exec
DELETE FROM scim_groups WHERE id = @id;

-- name: SCIMMembers :many
-- Who is in these groups.
SELECT m.group_id, p.id AS person_id, (CASE WHEN p.display_name <> '' THEN p.display_name ELSE p.user_name END)::text AS name
FROM scim_group_members m JOIN scim_people p ON p.id = m.person_id
WHERE m.group_id = ANY(@groups::uuid[])
ORDER BY m.group_id, p.created_at, p.id;

-- name: SCIMMemberships :many
-- The groups these people are in.
SELECT m.person_id, g.id AS group_id, g.display_name
FROM scim_group_members m JOIN scim_groups g ON g.id = m.group_id
WHERE m.person_id = ANY(@people::uuid[])
ORDER BY m.person_id, g.created_at, g.id;

-- name: SCIMPeopleAmong :many
SELECT id FROM scim_people WHERE id = ANY(@ids::uuid[]) AND deleted_at IS NULL;

-- name: SCIMGroupAmong :one
SELECT EXISTS (SELECT 1 FROM scim_groups WHERE id = ANY(@ids::uuid[]));

-- name: AddSCIMMembers :many
INSERT INTO scim_group_members (group_id, person_id) SELECT @group_id, unnest(@people::uuid[])
ON CONFLICT DO NOTHING RETURNING person_id;

-- name: RemoveSCIMMembers :many
DELETE FROM scim_group_members WHERE group_id = @group_id AND person_id = ANY(@people::uuid[]) RETURNING person_id;

-- name: KeepSCIMMembers :many
-- Takes everybody out of the group but these.
DELETE FROM scim_group_members WHERE group_id = @group_id AND person_id <> ALL(@people::uuid[]) RETURNING person_id;

-- name: BindSCIMPeople :many
-- Binds each record without an account to the one whose sub is the record's
-- external ID, if somebody active uses it and no other record had it.
UPDATE scim_people p SET subject = i.subject
FROM identities i JOIN users u ON u.id = i.user_id AND u.status = 'active'
WHERE p.subject IS NULL AND p.deleted_at IS NULL AND p.external_id <> ''
  AND i.provider = 'oidc' AND i.status = 'active' AND i.subject = @issuer::text || ' ' || p.external_id
  AND NOT EXISTS (SELECT 1 FROM scim_people b WHERE b.subject = i.subject)
  AND (sqlc.narg(people)::uuid[] IS NULL OR p.id = ANY(sqlc.narg(people)::uuid[]))
RETURNING p.id, i.user_id;

-- name: SCIMPersonOfAccount :one
-- The record that is somebody's who has just signed in: the one bound to the
-- account, or else the one the match rule names.
SELECT * FROM scim_people
WHERE deleted_at IS NULL AND (subject = @subject::text
    OR subject IS NULL AND CASE @match::text WHEN 'user_name' THEN lower(user_name) = lower(@login::text) ELSE external_id <> '' AND external_id = @external_id::text END)
ORDER BY subject NULLS LAST LIMIT 1;

-- name: SCIMTokenHolds :one
-- Whether the token a request came with still opens /scim/v2, now that its turn has come.
SELECT EXISTS (SELECT 1 FROM scim_tokens WHERE id = @id AND revoked_at IS NULL AND expires_at > @now AND issuer = @issuer);

-- name: ReleaseSCIMAccount :exec
-- An account whose record the provider deleted can get another record.
UPDATE scim_people SET subject = NULL WHERE subject = @subject::text AND deleted_at IS NOT NULL;

-- name: BindSCIMPerson :one
-- Returns whose account it is.
UPDATE scim_people SET subject = @subject::text WHERE id = @id
RETURNING (SELECT i.user_id FROM identities i WHERE i.provider = 'oidc' AND i.subject = @subject::text)::uuid AS user_id;

-- name: ApplySCIMAttributes :exec
-- What the records say of their people's place in the firm, where they say
-- anything (as SetDirectory). Only people whose values differ are written.
UPDATE users u
SET department = COALESCE(NULLIF(p.department, ''), u.department), job_title = COALESCE(NULLIF(p.job_title, ''), u.job_title),
    cost_centre = COALESCE(NULLIF(p.cost_centre, ''), u.cost_centre)
FROM scim_people p JOIN identities i ON i.provider = 'oidc' AND i.subject = p.subject AND i.status = 'active'
WHERE u.id = i.user_id AND company_provider() = 'oidc' AND scim_on() AND p.active AND p.deleted_at IS NULL
  AND (sqlc.narg(people)::uuid[] IS NULL OR p.id = ANY(sqlc.narg(people)::uuid[]))
  AND (p.department <> '' AND p.department IS DISTINCT FROM u.department OR p.job_title <> '' AND p.job_title IS DISTINCT FROM u.job_title
    OR p.cost_centre <> '' AND p.cost_centre IS DISTINCT FROM u.cost_centre);

-- name: SCIMGroupsStale :one
-- Whether external_groups says something else than the directory, about these
-- accounts or all of them.
SELECT EXISTS (
    SELECT 1 FROM (SELECT v.subject, v.group_id, v.name FROM scim_account_groups v WHERE sqlc.narg(subjects)::text[] IS NULL OR v.subject = ANY(sqlc.narg(subjects)::text[])) v
    FULL JOIN (SELECT e.subject, e.group_id, e.name FROM external_groups e
               WHERE e.provider = 'oidc' AND (sqlc.narg(subjects)::text[] IS NULL OR e.subject = ANY(sqlc.narg(subjects)::text[]))) e
        ON e.subject = v.subject AND e.group_id = v.group_id
    WHERE e.name IS DISTINCT FROM v.name OR e.subject IS NULL OR v.subject IS NULL);

-- name: DropStaleSCIMGroups :exec
DELETE FROM external_groups e
WHERE e.provider = 'oidc' AND (sqlc.narg(subjects)::text[] IS NULL OR e.subject = ANY(sqlc.narg(subjects)::text[]))
  AND NOT EXISTS (SELECT 1 FROM scim_account_groups v WHERE v.subject = e.subject AND v.group_id = e.group_id);

-- name: PutSCIMGroups :exec
INSERT INTO external_groups (provider, subject, group_id, name)
SELECT 'oidc', v.subject, v.group_id, v.name FROM scim_account_groups v
WHERE sqlc.narg(subjects)::text[] IS NULL OR v.subject = ANY(sqlc.narg(subjects)::text[])
ON CONFLICT (provider, subject, group_id) DO UPDATE SET name = excluded.name WHERE external_groups.name <> excluded.name;

-- name: SCIMAccounts :many
-- The accounts these records are bound to.
SELECT subject::text FROM scim_people WHERE id = ANY(@people::uuid[]) AND subject IS NOT NULL;

-- name: OIDCGroupsSource :one
SELECT oidc_groups_source()::text;

-- name: DropOIDCGroups :exec
DELETE FROM external_groups WHERE provider = 'oidc';
