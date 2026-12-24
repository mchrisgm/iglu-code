-- +goose Up
-- What the firm's SCIM directory says about leavers (extension spec §36.4) and
-- managers. A person it suspended is told from one the provider's own check
-- did: neither takes back what the other did.
ALTER TABLE users DROP CONSTRAINT users_suspended_reason_check;
ALTER TABLE users ADD CONSTRAINT users_suspended_reason_check CHECK (suspended_reason IN ('provider', 'manual', 'merged', 'directory'));

-- The accounts the directory knows, and whether it says that their person
-- works at the firm. Nothing while the directory is off.
CREATE VIEW scim_accounts AS
SELECT p.id AS person_id, i.user_id, i.subject, (p.active AND p.deleted_at IS NULL)::boolean AS here
FROM scim_people p JOIN identities i ON i.provider = 'oidc' AND i.subject = p.subject
WHERE scim_on();

-- Whether the directory says that somebody works at the firm.
CREATE FUNCTION directory_vouches(who uuid) RETURNS boolean
LANGUAGE sql STABLE AS $$
    SELECT EXISTS (SELECT 1 FROM scim_accounts a WHERE a.user_id = who AND a.here)
$$;

-- Whether the directory keeps somebody out: it says that they left, and it is
-- the company sign-in's or they have no other way in. As when a provider's own
-- check fails (spec §4).
CREATE FUNCTION directory_refuses(who uuid) RETURNS boolean
LANGUAGE sql STABLE AS $$
    SELECT EXISTS (SELECT 1 FROM scim_accounts a WHERE a.user_id = who AND NOT a.here)
       AND (company_provider() = 'oidc' OR NOT EXISTS (
            SELECT 1 FROM identities o
            WHERE o.user_id = who AND o.provider <> 'oidc' AND o.status = 'active' AND o.provider = ANY(login_providers())))
$$;

-- Who a record names as somebody's manager: by the id of the manager's record,
-- as the standard says, or by the provider's own ID or the user name.
CREATE FUNCTION scim_manager(ref text) RETURNS uuid
LANGUAGE sql STABLE AS $$
    SELECT i.user_id
    FROM scim_people m JOIN identities i ON i.provider = 'oidc' AND i.subject = m.subject
    WHERE ref <> '' AND m.deleted_at IS NULL
      AND (m.id = CASE WHEN ref ~* '^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$' THEN ref::uuid END
        OR m.external_id = ref AND m.external_id <> ''
        OR lower(m.user_name) = lower(ref))
    ORDER BY (m.id::text = lower(ref)) DESC, (m.external_id = ref) DESC LIMIT 1
$$;

-- +goose Down
DROP FUNCTION scim_manager(text);
DROP FUNCTION directory_refuses(uuid);
DROP FUNCTION directory_vouches(uuid);
DROP VIEW scim_accounts;
UPDATE users SET suspended_reason = 'provider' WHERE suspended_reason = 'directory';
ALTER TABLE users DROP CONSTRAINT users_suspended_reason_check;
ALTER TABLE users ADD CONSTRAINT users_suspended_reason_check CHECK (suspended_reason IN ('provider', 'manual', 'merged'));
