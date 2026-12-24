-- +goose Up
-- The providers on the sign-in page: identity.login_providers, and always the
-- company sign-in. An account at any other, such as one that can only be
-- linked, is no way in (extension spec §35.2). The setting has a row only once
-- somebody changed it.
CREATE FUNCTION login_providers() RETURNS text[]
LANGUAGE sql STABLE AS $$
    SELECT ARRAY[company_provider()] || array_remove(COALESCE((SELECT ARRAY(SELECT jsonb_array_elements_text(value_json)) FROM settings WHERE key = 'identity.login_providers'), ARRAY['microsoft', 'github']), company_provider())
$$;

-- +goose Down
DROP FUNCTION login_providers();
