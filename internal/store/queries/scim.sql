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
-- The record of somebody it keeps out stays, or their next sign-in would undo that.
DELETE FROM scim_people p WHERE p.deleted_at < @before
  AND NOT EXISTS (SELECT 1 FROM identities i JOIN users u ON u.id = i.user_id
                  WHERE i.provider = 'oidc' AND i.subject = p.subject AND u.status = 'suspended');

-- name: SCIMLeavers :many
-- The people who can still sign in and whom the directory keeps out.
SELECT u.id FROM users u
WHERE u.status = 'active' AND u.id IN (SELECT a.user_id FROM scim_accounts a WHERE NOT a.here
    AND (sqlc.narg(people)::uuid[] IS NULL OR a.person_id = ANY(sqlc.narg(people)::uuid[])))
  AND directory_refuses(u.id)
ORDER BY u.id FOR NO KEY UPDATE;

-- name: SuspendSCIMLeavers :exec
-- Their jobs end now, on whichever server runs them; changes of users.status
-- see to their igloos the same way.
WITH gone AS (UPDATE users SET status = 'suspended', suspended_reason = 'directory', suspended_at = @now WHERE id = ANY(@ids::uuid[]) RETURNING id)
SELECT pg_notify('iglu_changes', 'worker:jobs') FROM gone LIMIT 1;

-- name: EndSCIMSessions :exec
-- Those of the people it suspended, and those that others the directory says
-- have left began with this provider.
DELETE FROM sessions s
WHERE s.user_id = ANY(@suspended::uuid[])
   OR s.auth_provider = 'oidc' AND s.user_id IN (SELECT a.user_id FROM scim_accounts a WHERE NOT a.here
        AND (sqlc.narg(people)::uuid[] IS NULL OR a.person_id = ANY(sqlc.narg(people)::uuid[])));

-- name: ReinstateSCIMPeople :many
-- Lifts what the directory did to people it says are here, and nothing else.
-- Where the provider itself refuses the account they sign in with, its own
-- suspension takes the place of this one: a sign-in there lifts that.
UPDATE users u
SET status = CASE WHEN r.refused THEN 'suspended' ELSE 'active' END,
    suspended_reason = CASE WHEN r.refused THEN 'provider' END,
    suspended_at = CASE WHEN r.refused THEN u.suspended_at END
FROM (SELECT a.user_id, bool_or(i.provider = company_provider() AND i.status = 'disabled')
             OR NOT bool_or(i.status = 'active' AND i.provider = ANY(login_providers())) AS refused
      FROM scim_accounts a JOIN identities i ON i.user_id = a.user_id
      WHERE a.here AND (sqlc.narg(people)::uuid[] IS NULL OR a.person_id = ANY(sqlc.narg(people)::uuid[]))
      GROUP BY a.user_id) r
WHERE u.id = r.user_id AND u.suspended_reason = 'directory'
RETURNING u.id, (u.status = 'active')::boolean AS back;

-- name: SCIMSuspendedSince :one
-- How many people the directory has suspended since then.
SELECT count(*) FROM users WHERE suspended_reason = 'directory' AND suspended_at > @since;

-- name: DirectorySays :one
-- What the directory says of somebody, whatever account they sign in with.
SELECT directory_vouches(@who::uuid)::boolean AS vouches, directory_refuses(@who::uuid)::boolean AS refuses;

-- name: SCIMAccountLeft :one
-- Whether the provider deleted the record this account belonged to, or says
-- that its person left.
SELECT EXISTS (SELECT 1 FROM scim_people WHERE subject = @subject::text AND (deleted_at IS NOT NULL OR NOT active));

-- name: PeopleWithoutSCIM :one
-- How many people can sign in now and could not once an active record is
-- needed (identity.scim_required).
SELECT count(*) FROM users u
WHERE u.status = 'active' AND NOT directory_vouches(u.id)
  AND EXISTS (SELECT 1 FROM identities i WHERE i.user_id = u.id AND i.status = 'active' AND i.provider = ANY(login_providers()));

-- name: EndSessionsWithoutSCIM :execrows
-- Signs out everybody without an active record, on their computers too.
-- Break-glass is no provider, and stays.
WITH tokens AS (UPDATE cli_tokens t SET revoked_at = @now WHERE t.revoked_at IS NULL AND NOT directory_vouches(t.user_id)
    AND NOT EXISTS (SELECT 1 FROM break_glass b WHERE b.user_id = t.user_id))
DELETE FROM sessions s WHERE s.auth_provider <> 'breakglass' AND NOT directory_vouches(s.user_id);

-- name: SCIMRecordByEmail :one
-- The active person with this address, for an invitation, and whether they use
-- Iglu already. A user name that is the address counts before a mailbox.
SELECT p.id, (CASE WHEN p.display_name <> '' THEN p.display_name ELSE p.user_name END)::text AS name, p.department,
       EXISTS (SELECT 1 FROM identities i WHERE i.provider = 'oidc' AND i.subject = p.subject)::boolean AS known
FROM scim_people p
WHERE scim_on() AND p.deleted_at IS NULL AND p.active AND (lower(p.user_name) = @email::text OR lower(p.email) = @email::text)
ORDER BY (lower(p.user_name) = @email::text) DESC, p.created_at LIMIT 1;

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
-- anything, and who manages them (as SetDirectory). Only people whose values
-- differ are written.
UPDATE users u
SET department = COALESCE(NULLIF(p.department, ''), u.department), job_title = COALESCE(NULLIF(p.job_title, ''), u.job_title),
    cost_centre = COALESCE(NULLIF(p.cost_centre, ''), u.cost_centre), manager_user_id = NULLIF(m.manager, u.id)
FROM scim_people p JOIN identities i ON i.provider = 'oidc' AND i.subject = p.subject AND i.status = 'active'
CROSS JOIN LATERAL (SELECT scim_manager(p.manager) AS manager) m
WHERE u.id = i.user_id AND company_provider() = 'oidc' AND scim_on() AND p.active AND p.deleted_at IS NULL
  AND (sqlc.narg(people)::uuid[] IS NULL OR p.id = ANY(sqlc.narg(people)::uuid[]))
  AND (p.department <> '' AND p.department IS DISTINCT FROM u.department OR p.job_title <> '' AND p.job_title IS DISTINCT FROM u.job_title
    OR p.cost_centre <> '' AND p.cost_centre IS DISTINCT FROM u.cost_centre OR NULLIF(m.manager, u.id) IS DISTINCT FROM u.manager_user_id);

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

-- name: RulesOfManagers :many
-- What nobody could approve or review while Iglu does not know people's
-- managers (extension spec §36.7): download approval that names only the line
-- manager, data access that needs the manager too, and reviews by managers.
SELECT 'Download approval for everyone'::text AS rule FROM settings
WHERE key = 'features.download_approval' AND value_json->'approvers' = '["line_manager"]'
UNION ALL
SELECT 'Download approval in the policy ' || name FROM policies
WHERE fields #> '{features.download_approval,approvers}' = '["line_manager"]'
UNION ALL
SELECT 'Data access in the policy ' || name FROM policies
WHERE jsonb_path_exists(fields, '$."data.data_access"[*].requires_approval ? (@ == "owner_and_manager")')
   OR jsonb_path_exists(fields, '$."data.data_access_restrict"[*].force_approval ? (@ == "owner_and_manager")')
UNION ALL
SELECT 'The access review ' || name FROM access_review_campaigns WHERE reviewer_rule = 'managers' AND status = 'scheduled'
ORDER BY 1
LIMIT 50;
