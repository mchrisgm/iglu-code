-- name: GetIdentity :one
SELECT i.user_id, i.status AS identity_status, u.status AS user_status, u.suspended_reason
FROM identities i
JOIN users u ON u.id = i.user_id
WHERE i.provider = $1 AND i.subject = $2;

-- name: CreateUser :one
INSERT INTO users (display_name, email, last_login_at)
VALUES ($1, $2, $3)
RETURNING id;

-- name: CreateIdentity :exec
INSERT INTO identities (provider, subject, user_id, login, linked_at)
VALUES ($1, $2, $3, $4, $5);

-- name: RecordLogin :exec
-- The provider is the source of the name, e-mail and login, so each sign-in
-- refreshes them. A person with an account at the company sign-in keeps its
-- name and e-mail: audit records use them, and a GitHub profile is
-- self-written.
WITH renamed AS (
    UPDATE identities SET login = sqlc.arg(login)
    WHERE identities.provider = sqlc.arg(provider) AND identities.subject = sqlc.arg(subject)
)
UPDATE users
SET last_login_at = sqlc.arg(at),
    display_name = CASE WHEN sqlc.arg(provider)::text <> (SELECT company_provider()) AND EXISTS (SELECT 1 FROM identities m WHERE m.user_id = users.id AND m.provider = (SELECT company_provider()))
        THEN users.display_name ELSE sqlc.arg(display_name) END,
    email = CASE WHEN sqlc.arg(provider)::text <> (SELECT company_provider()) AND EXISTS (SELECT 1 FROM identities m WHERE m.user_id = users.id AND m.provider = (SELECT company_provider()))
        THEN users.email ELSE sqlc.arg(email) END
WHERE id = sqlc.arg(user_id);

-- name: CreateSession :exec
INSERT INTO sessions (id_hash, user_id, auth_provider, ip, user_agent, created_at, last_seen_at, expires_at, authenticated_at)
VALUES ($1, $2, $3, $4, $5, $6, $6, $7, $8);

-- name: RenewSession :execrows
-- The person of session @renews signed in again from it: what they opened
-- with it stays theirs, and its old cookie is nobody's.
UPDATE sessions SET id_hash = @id_hash, was = (ARRAY[id_hash] || was)[1:20], auth_provider = @auth_provider, ip = @ip, user_agent = @user_agent,
    created_at = @created_at, last_seen_at = @created_at, expires_at = @expires_at, authenticated_at = @authenticated_at
WHERE id_hash = @renews AND user_id = @user_id;

-- name: RenewedSession :one
-- The hash that a session renewed since @id_hash has now.
SELECT id_hash FROM sessions WHERE @id_hash::bytea = ANY(was);

-- name: GetSession :one
SELECT s.user_id, s.auth_provider, s.created_at, s.last_seen_at, s.expires_at, s.authenticated_at,
       u.display_name, u.email, u.status AS user_status, (s.auth_provider = company_provider())::boolean AS company
FROM sessions s
JOIN users u ON u.id = s.user_id
WHERE s.id_hash = $1;

-- name: TouchSession :execrows
UPDATE sessions SET last_seen_at = $2 WHERE id_hash = $1;

-- name: DeleteSession :exec
DELETE FROM sessions WHERE id_hash = $1;

-- name: DeleteExpiredSessions :execrows
DELETE FROM sessions WHERE expires_at < $1 OR last_seen_at < $2;

-- name: ListSessions :many
-- The live sessions of the person who holds session $1, that one first.
-- shortcut: newest 100 only, no paging; a person can open at most a few
-- hundred sessions within one lifetime, and "sign out other sessions" ends
-- them all whatever is listed.
SELECT s.user_id, s.auth_provider, s.ip, s.user_agent, s.created_at, s.last_seen_at, s.expires_at,
       (s.id_hash = sqlc.arg(current)::bytea)::boolean AS current
FROM sessions s
WHERE s.user_id = (SELECT c.user_id FROM sessions c WHERE c.id_hash = sqlc.arg(current)::bytea)
  AND s.expires_at > sqlc.arg(now)::timestamptz
  AND s.last_seen_at >= sqlc.arg(idle_since)::timestamptz
ORDER BY current DESC, s.last_seen_at DESC
LIMIT 100;

-- name: DeleteOtherSessions :many
-- Ends every session of the person who holds session $1, except that one,
-- and returns what the caller needs to tell which of them were still live.
DELETE FROM sessions s
WHERE s.user_id = (SELECT c.user_id FROM sessions c WHERE c.id_hash = $1)
  AND s.id_hash <> $1
RETURNING s.user_id, s.auth_provider, s.created_at, s.last_seen_at, s.expires_at;

-- name: ListIdentities :many
-- A user's provider accounts, oldest link first, and whether they can sign in
-- with each.
SELECT provider, subject, login, status, linked_at, (status = 'active' AND provider = ANY(login_providers()))::boolean AS way_in
FROM identities
WHERE user_id = $1
ORDER BY linked_at, provider;

-- name: LockUser :one
-- Linking and unlinking take this lock first, so each decides on a set of
-- accounts no other request is changing.
SELECT id FROM users WHERE id = $1 FOR UPDATE;

-- name: SetIdentityLogin :exec
UPDATE identities SET login = $3 WHERE provider = $1 AND subject = $2;

-- name: DeleteIdentity :exec
DELETE FROM identities WHERE user_id = $1 AND provider = $2;

-- name: DeleteSessionsByProvider :execrows
-- Sessions signed in with an account end when that account is unlinked.
DELETE FROM sessions WHERE user_id = $1 AND auth_provider = $2;

-- name: SetRefreshToken :exec
UPDATE identities SET refresh_token = $3 WHERE provider = $1 AND subject = $2;

-- name: SetAccessToken :exec
UPDATE identities SET access_token = $3, access_expires_at = $4 WHERE provider = $1 AND subject = $2;

-- name: AccessTokenOfUser :one
-- The access token held for one person's active account. It waits for a
-- server that is refreshing the account, since that ends the token here.
SELECT i.subject, i.access_token, i.access_expires_at
FROM identities i
JOIN users u ON u.id = i.user_id
WHERE i.user_id = $1 AND i.provider = $2 AND i.status = 'active' AND u.status = 'active'
FOR SHARE OF i;

-- name: LockRefreshTokens :many
-- Every stored token, locked so a sign-in cannot replace one while key
-- rotation seals it again.
SELECT provider, subject, refresh_token
FROM identities
WHERE refresh_token IS NOT NULL
ORDER BY provider, subject
FOR UPDATE;

-- name: NextDueToken :one
-- One active account of an active user whose provider has not been asked
-- since due_before, longest wait first. The account and its user stay locked
-- until the transaction ends; rows another server is working on are skipped,
-- so two servers never spend the same refresh token. The account's key does
-- not change here, so what only refers to it, such as its groups, need not wait.
SELECT i.provider, i.subject, i.user_id, i.login, i.refresh_token, i.token_client
FROM identities i
JOIN users u ON u.id = i.user_id
WHERE i.refresh_token IS NOT NULL AND i.status = 'active' AND u.status = 'active'
  AND (i.token_checked_at IS NULL OR i.token_checked_at <= sqlc.arg(due_before)::timestamptz)
ORDER BY i.token_checked_at NULLS FIRST
LIMIT 1
FOR NO KEY UPDATE OF u, i SKIP LOCKED;

-- name: TokenOfUser :one
-- One person's active account at a provider, locked as NextDueToken locks
-- it, but waiting for a server that is checking it now. One whose check was
-- put off for a day (AnotherClient) is not asked now either; the hour
-- is for servers whose clocks differ.
SELECT i.provider, i.subject, i.user_id, i.login, i.refresh_token, i.token_client
FROM identities i
JOIN users u ON u.id = i.user_id
WHERE i.user_id = $1 AND i.provider = $2 AND i.status = 'active' AND u.status = 'active'
  AND (i.token_checked_at IS NULL OR i.token_checked_at <= now() + interval '1 hour')
FOR NO KEY UPDATE OF u, i;

-- name: MarkTokenChecked :exec
-- @client is the client ID that got an answer, or empty when none did.
UPDATE identities SET token_checked_at = @token_checked_at, token_client = COALESCE(NULLIF(@client::text, ''), token_client)
WHERE provider = @provider AND subject = @subject;

-- name: DisableIdentity :exec
-- The provider no longer vouches for the account, so its tokens are useless.
UPDATE identities SET status = 'disabled', refresh_token = NULL, access_token = NULL, access_expires_at = NULL, token_checked_at = $3
WHERE provider = $1 AND subject = $2;

-- name: CountOIDCAccountsElsewhere :one
-- The accounts in use at another OIDC provider than this one.
SELECT count(*) FROM identities WHERE provider = 'oidc' AND status = 'active' AND issuer <> @issuer::text;

-- name: DisableOIDCAccountsElsewhere :one
-- The firm moved to the OIDC provider @issuer, so nobody vouches for the
-- accounts at the one before (extension spec §34.6). Someone left with no
-- account to sign in with loses the iglu command's sign-ins too.
WITH gone AS (
    UPDATE identities SET status = 'disabled', refresh_token = NULL, access_token = NULL, access_expires_at = NULL, token_checked_at = now()
    WHERE provider = 'oidc' AND status = 'active' AND issuer <> @issuer::text
    RETURNING subject, user_id
), no_groups AS (
    DELETE FROM external_groups e USING gone WHERE e.provider = 'oidc' AND e.subject = gone.subject
), signed_out AS (
    DELETE FROM sessions s USING gone WHERE s.auth_provider = 'oidc' AND s.user_id = gone.user_id
), no_command AS (
    UPDATE cli_tokens t SET revoked_at = now() FROM gone
    WHERE t.user_id = gone.user_id AND t.revoked_at IS NULL
      AND NOT EXISTS (SELECT 1 FROM identities i WHERE i.user_id = gone.user_id AND i.provider <> 'oidc' AND i.status = 'active' AND i.provider = ANY(login_providers()))
)
SELECT count(*) FROM gone;

-- name: CountOIDCTokens :one
SELECT count(*) FROM identities WHERE provider = 'oidc' AND refresh_token IS NOT NULL;

-- name: AnotherClient :exec
-- The provider refuses a refresh token to any client but the one it was made
-- for, as it does a leaver's. So the account @subject, or everybody's when that
-- is empty, is not asked about with the old one until @until, and signing in
-- once more brings a new one. Whoever that would not help, because they signed
-- in with another account of theirs, stays signed in; so does @by, who can then
-- still put a wrong client ID right.
WITH before AS (
    UPDATE identities SET token_checked_at = @until, token_client = ''
    WHERE provider = @provider AND refresh_token IS NOT NULL AND (@subject::text = '' OR subject = @subject)
    RETURNING user_id
), signed_out AS (
    DELETE FROM sessions s USING before
    WHERE s.user_id = before.user_id AND s.user_id <> @by::uuid AND (s.auth_provider = @provider OR @provider = company_provider())
)
UPDATE cli_tokens t SET revoked_at = now() FROM before
WHERE t.user_id = before.user_id AND t.revoked_at IS NULL AND @provider = company_provider();

-- name: DropTokenOfAnotherClient :exec
-- Somebody signed in again, with @client, and the provider sent no new refresh
-- token.
UPDATE identities SET refresh_token = NULL
WHERE provider = @provider AND subject = @subject
  AND (token_checked_at > now() + interval '1 hour' OR @client::text <> '' AND token_client NOT IN ('', @client::text));

-- name: PeopleLeftOut :many
-- The active people who can sign in now and could not with only @providers on
-- the sign-in page (extension spec §35.4). Break-glass has its own way in.
SELECT u.id, u.display_name
FROM users u
WHERE u.status = 'active'
  AND EXISTS (SELECT 1 FROM identities i WHERE i.user_id = u.id AND i.status = 'active' AND i.provider = ANY(login_providers()))
  AND NOT EXISTS (SELECT 1 FROM identities i WHERE i.user_id = u.id AND i.status = 'active' AND i.provider = ANY(@providers::text[]))
ORDER BY u.display_name, u.id;

-- name: SuspendLeftOut :exec
-- Their providers let them in no more, so signing in again with one that is
-- back on the page reinstates them, as after a provider's refusal.
WITH gone AS (
    UPDATE users SET status = 'suspended', suspended_reason = 'provider', suspended_at = now()
    WHERE id = ANY(@ids::uuid[]) AND status = 'active'
    RETURNING id
)
DELETE FROM sessions s USING gone WHERE s.user_id = gone.id;

-- name: SaveSignInTest :exec
INSERT INTO sign_in_tests (provider, settings_hash, passed, report_json, tested_by, tested_at)
VALUES ('oidc', @settings_hash, @passed, @report_json, @tested_by, @tested_at)
ON CONFLICT (provider) DO UPDATE SET settings_hash = EXCLUDED.settings_hash, passed = EXCLUDED.passed, report_json = EXCLUDED.report_json,
    tested_by = EXCLUDED.tested_by, tested_at = EXCLUDED.tested_at;

-- name: GetSignInTest :one
SELECT t.settings_hash, t.passed, t.report_json, t.tested_at, u.display_name AS tested_by
FROM sign_in_tests t JOIN users u ON u.id = t.tested_by
WHERE t.provider = 'oidc';

-- name: EnableIdentity :exec
UPDATE identities SET status = 'active' WHERE provider = $1 AND subject = $2;

-- name: SuspendUser :exec
UPDATE users SET status = 'suspended', suspended_reason = $2, suspended_at = now() WHERE id = $1 AND status = 'active';

-- name: SuspendUserByHand :execrows
-- Also for someone a provider suspended: by hand outranks it, so a provider
-- vouching again does not let them back in.
-- A merged user stays merged.
UPDATE users SET status = 'suspended', suspended_reason = 'manual', suspended_at = COALESCE(suspended_at, now())
WHERE id = $1 AND suspended_reason IS DISTINCT FROM 'merged';

-- name: UserMergedInto :one
SELECT merged_into FROM users WHERE id = $1;

-- name: ReinstateUserByHand :one
-- While the company sign-in refuses their account, or the SCIM directory says
-- that they left, taking back a suspension by hand leaves that one. An OIDC
-- provider that the firm has left refuses nobody any more.
UPDATE users u
SET status = CASE WHEN r.by <> '' THEN 'suspended' ELSE 'active' END,
    suspended_reason = NULLIF(r.by, ''),
    suspended_at = CASE WHEN r.by <> '' THEN u.suspended_at END
FROM (SELECT CASE WHEN directory_refuses($1) THEN 'directory'
                  WHEN EXISTS (SELECT 1 FROM identities i WHERE i.user_id = $1 AND i.provider = company_provider() AND i.status = 'disabled'
                                 AND (i.provider <> 'oidc' OR i.issuer = COALESCE((SELECT value_json #>> '{}' FROM settings WHERE key = 'identity.oidc_issuer'), i.issuer))) THEN 'provider'
                  ELSE '' END AS by) r
WHERE u.id = $1 AND u.suspended_reason = 'manual'
RETURNING r.by::text AS still_by;

-- name: ReinstateUser :exec
UPDATE users SET status = 'active', suspended_reason = NULL, suspended_at = NULL WHERE id = $1;

-- name: DeleteUserSessions :execrows
DELETE FROM sessions WHERE user_id = $1;

-- name: ExternalGroupsOf :many
SELECT group_id, name FROM external_groups WHERE provider = $1 AND subject = $2;

-- name: DeleteExternalGroups :exec
DELETE FROM external_groups WHERE provider = $1 AND subject = $2;

-- name: AddExternalGroups :exec
-- ids and names are parallel arrays.
INSERT INTO external_groups (provider, subject, group_id, name)
SELECT sqlc.arg(provider), sqlc.arg(subject), unnest(sqlc.arg(ids)::text[]), unnest(sqlc.arg(names)::text[]);

-- name: SetDirectory :exec
-- Only the company sign-in says this (spec §35.1); what another provider says
-- changes nothing. The manager is whoever holds the manager's account of the
-- same provider; NULL while nobody does, and nobody is their own manager.
-- What the person's SCIM record says counts before it (§36.3).
UPDATE users u
SET department = NULLIF(COALESCE(NULLIF(r.department, ''), @department::text), ''),
    job_title = NULLIF(COALESCE(NULLIF(r.job_title, ''), @job_title::text), ''),
    cost_centre = NULLIF(COALESCE(NULLIF(r.cost_centre, ''), @cost_centre::text), ''),
    manager_user_id = CASE WHEN r.id IS NOT NULL THEN NULLIF(scim_manager(r.manager), u.id) ELSE (
        SELECT m.user_id FROM identities m
        WHERE m.provider = @provider AND m.subject = @manager_subject::text AND m.user_id <> u.id
    ) END
FROM identities i
LEFT JOIN scim_people r ON i.provider = 'oidc' AND r.subject = i.subject AND r.active AND r.deleted_at IS NULL AND scim_on()
WHERE i.provider = @provider AND i.subject = @subject AND u.id = i.user_id AND i.provider = company_provider();

-- name: ListProviderSessions :many
-- The sessions of some people signed in with one provider that the general
-- timeouts have not ended.
SELECT user_id, auth_provider, created_at, last_seen_at, expires_at
FROM sessions
WHERE auth_provider = @provider AND user_id = ANY(@user_ids::uuid[])
  AND expires_at > @now AND last_seen_at >= @idle_since;

-- name: ListUsers :many
-- People for the admin area, by name: the whole organisation (@everywhere)
-- or some cost centres, optionally of one status, optionally those whose name
-- or an account's sign-in name contains @query. position() and not LIKE, so
-- nothing in the query is a wildcard.
-- shortcut: reads every user; move to a trigram index past some 50,000 users.
SELECT u.id, u.display_name, u.status, coalesce(u.suspended_reason, '')::text AS suspended_reason,
       coalesce(u.department, '')::text AS department, coalesce(u.job_title, '')::text AS job_title,
       coalesce(u.cost_centre, '')::text AS cost_centre, u.last_login_at,
       coalesce(m.display_name, '')::text AS merged_into,
       EXISTS (SELECT 1 FROM break_glass b WHERE b.user_id = u.id)::bool AS break_glass
FROM users u
LEFT JOIN users m ON m.id = u.merged_into
WHERE (@everywhere::bool OR u.cost_centre = ANY(@cost_centres::text[])
       OR EXISTS (SELECT 1 FROM member_groups_of(u.id) AS g WHERE g = ANY(@groups::uuid[])))
  AND (@status::text = '' OR u.status = @status::text)
  AND (@query::text = ''
       OR position(lower(@query::text) in lower(u.display_name)) > 0
       OR EXISTS (SELECT 1 FROM identities i WHERE i.user_id = u.id AND position(lower(@query::text) in lower(i.login)) > 0))
ORDER BY u.display_name, u.id
LIMIT @max_rows;

-- name: ListIdentitiesOfUsers :many
-- The provider accounts of some users, oldest link first.
SELECT user_id, provider, login, status, linked_at
FROM identities
WHERE user_id = ANY(@user_ids::uuid[])
ORDER BY linked_at, provider;

-- name: SetADOPushLink :exec
INSERT INTO ado_push_links (user_id, subject, refresh_token, manage) VALUES ($1, $2, $3, $4)
ON CONFLICT (user_id) DO UPDATE SET subject = EXCLUDED.subject, refresh_token = EXCLUDED.refresh_token, manage = EXCLUDED.manage, linked_at = now();

-- name: GetADOPushLink :one
SELECT user_id, subject, refresh_token, linked_at, manage FROM ado_push_links WHERE user_id = $1;

-- name: SetADOPushToken :exec
UPDATE ado_push_links SET refresh_token = $2 WHERE user_id = $1;

-- name: DeleteADOPushLink :execrows
DELETE FROM ado_push_links WHERE user_id = $1;

-- name: LockADOPushTokens :many
SELECT user_id, subject, refresh_token FROM ado_push_links FOR UPDATE;
