-- +goose Up
-- The company sign-in (extension spec §35.1): the one provider that says who
-- works at the firm and whose accounts carry admin rights. The rules that used
-- to name Microsoft ask this instead. The setting has a row only once somebody
-- changed it.
CREATE FUNCTION company_provider() RETURNS text
LANGUAGE sql STABLE AS $$
    SELECT COALESCE((SELECT value_json #>> '{}' FROM settings WHERE key = 'identity.company_provider'), 'microsoft')
$$;

-- What a role is given to when it is given to a group of the company sign-in.
-- Assignments to groups of the other kind stay, and do not count.
CREATE FUNCTION company_group_type() RETURNS text
LANGUAGE sql STABLE AS $$
    SELECT CASE company_provider() WHEN 'microsoft' THEN 'entra_group' ELSE 'oidc_group' END
$$;

CREATE OR REPLACE FUNCTION role_groups_of(person uuid) RETURNS SETOF uuid
LANGUAGE sql STABLE AS $$
    WITH RECURSIVE held(group_id) AS (
        SELECT m.group_id FROM group_members m
        WHERE m.user_id = person AND (m.expires_at IS NULL OR m.expires_at > now())
        UNION
        SELECT l.group_id
        FROM group_external_links l
        JOIN external_groups e ON e.provider = l.provider AND e.group_id = l.group_ref
        JOIN identities i ON i.provider = e.provider AND i.subject = e.subject AND i.status = 'active'
        WHERE i.user_id = person AND l.provider = (SELECT company_provider())
        UNION
        SELECT p.parent_group_id FROM held JOIN group_parents p ON p.group_id = held.group_id
    )
    SELECT group_id FROM held
$$;

-- An account at the firm's OpenID Connect provider.
ALTER TABLE identities DROP CONSTRAINT identities_provider_check;
ALTER TABLE identities ADD CONSTRAINT identities_provider_check CHECK (provider IN ('microsoft', 'github', 'oidc'));
ALTER TABLE sessions DROP CONSTRAINT sessions_auth_provider_check;
ALTER TABLE sessions ADD CONSTRAINT sessions_auth_provider_check CHECK (auth_provider IN ('microsoft', 'github', 'breakglass', 'oidc'));
ALTER TABLE group_external_links DROP CONSTRAINT group_external_links_provider_check;
ALTER TABLE group_external_links ADD CONSTRAINT group_external_links_provider_check CHECK (provider IN ('microsoft', 'github', 'oidc'));
ALTER TABLE role_assignments DROP CONSTRAINT role_assignments_principal_type_check;
ALTER TABLE role_assignments ADD CONSTRAINT role_assignments_principal_type_check CHECK (principal_type IN ('user', 'iglu_group', 'entra_group', 'oidc_group'));
ALTER TABLE audit_events DROP CONSTRAINT audit_events_auth_provider_check;
ALTER TABLE audit_events ADD CONSTRAINT audit_events_auth_provider_check CHECK (auth_provider IN ('', 'microsoft', 'github', 'breakglass', 'cli', 'oidc'));

-- +goose Down
ALTER TABLE audit_events DROP CONSTRAINT audit_events_auth_provider_check;
ALTER TABLE audit_events ADD CONSTRAINT audit_events_auth_provider_check CHECK (auth_provider IN ('', 'microsoft', 'github', 'breakglass', 'cli')) NOT VALID;
DELETE FROM role_assignments WHERE principal_type = 'oidc_group';
ALTER TABLE role_assignments DROP CONSTRAINT role_assignments_principal_type_check;
ALTER TABLE role_assignments ADD CONSTRAINT role_assignments_principal_type_check CHECK (principal_type IN ('user', 'iglu_group', 'entra_group'));
DELETE FROM group_external_links WHERE provider = 'oidc';
ALTER TABLE group_external_links DROP CONSTRAINT group_external_links_provider_check;
ALTER TABLE group_external_links ADD CONSTRAINT group_external_links_provider_check CHECK (provider IN ('microsoft', 'github'));
DELETE FROM sessions WHERE auth_provider = 'oidc';
ALTER TABLE sessions DROP CONSTRAINT sessions_auth_provider_check;
ALTER TABLE sessions ADD CONSTRAINT sessions_auth_provider_check CHECK (auth_provider IN ('microsoft', 'github', 'breakglass'));
DELETE FROM identities WHERE provider = 'oidc';
ALTER TABLE identities DROP CONSTRAINT identities_provider_check;
ALTER TABLE identities ADD CONSTRAINT identities_provider_check CHECK (provider IN ('microsoft', 'github'));

CREATE OR REPLACE FUNCTION role_groups_of(person uuid) RETURNS SETOF uuid
LANGUAGE sql STABLE AS $$
    WITH RECURSIVE held(group_id) AS (
        SELECT m.group_id FROM group_members m
        WHERE m.user_id = person AND (m.expires_at IS NULL OR m.expires_at > now())
        UNION
        SELECT l.group_id
        FROM group_external_links l
        JOIN external_groups e ON e.provider = l.provider AND e.group_id = l.group_ref
        JOIN identities i ON i.provider = e.provider AND i.subject = e.subject AND i.status = 'active'
        WHERE i.user_id = person AND l.provider = 'microsoft'
        UNION
        SELECT p.parent_group_id FROM held JOIN group_parents p ON p.group_id = held.group_id
    )
    SELECT group_id FROM held
$$;
DROP FUNCTION company_group_type();
DROP FUNCTION company_provider();
