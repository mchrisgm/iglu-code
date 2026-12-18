-- +goose Up
-- Every change that can alter someone's entitlements (spec §5.3) tells the
-- server instances to drop their cached entitlements, so it takes effect
-- everywhere within a second (§26). One notice per statement; Postgres sends
-- it on commit and folds repeats within a transaction into one.
-- +goose StatementBegin
CREATE FUNCTION notify_entitlements() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM pg_notify('iglu_entitlements', TG_TABLE_NAME);
    RETURN NULL;
END
$$;
-- +goose StatementEnd

CREATE TRIGGER entitlements_groups AFTER INSERT OR UPDATE OR DELETE OR TRUNCATE ON groups
    FOR EACH STATEMENT EXECUTE FUNCTION notify_entitlements();
CREATE TRIGGER entitlements_group_parents AFTER INSERT OR UPDATE OR DELETE OR TRUNCATE ON group_parents
    FOR EACH STATEMENT EXECUTE FUNCTION notify_entitlements();
CREATE TRIGGER entitlements_group_members AFTER INSERT OR UPDATE OR DELETE OR TRUNCATE ON group_members
    FOR EACH STATEMENT EXECUTE FUNCTION notify_entitlements();
CREATE TRIGGER entitlements_group_external_links AFTER INSERT OR UPDATE OR DELETE OR TRUNCATE ON group_external_links
    FOR EACH STATEMENT EXECUTE FUNCTION notify_entitlements();
CREATE TRIGGER entitlements_external_groups AFTER INSERT OR UPDATE OR DELETE OR TRUNCATE ON external_groups
    FOR EACH STATEMENT EXECUTE FUNCTION notify_entitlements();
CREATE TRIGGER entitlements_identities AFTER INSERT OR UPDATE OR DELETE OR TRUNCATE ON identities
    FOR EACH STATEMENT EXECUTE FUNCTION notify_entitlements();
CREATE TRIGGER entitlements_policies AFTER INSERT OR UPDATE OR DELETE OR TRUNCATE ON policies
    FOR EACH STATEMENT EXECUTE FUNCTION notify_entitlements();
CREATE TRIGGER entitlements_group_policies AFTER INSERT OR UPDATE OR DELETE OR TRUNCATE ON group_policies
    FOR EACH STATEMENT EXECUTE FUNCTION notify_entitlements();
CREATE TRIGGER entitlements_settings AFTER INSERT OR UPDATE OR DELETE OR TRUNCATE ON settings
    FOR EACH STATEMENT EXECUTE FUNCTION notify_entitlements();
CREATE TRIGGER entitlements_setting_ceilings AFTER INSERT OR UPDATE OR DELETE OR TRUNCATE ON setting_ceilings
    FOR EACH STATEMENT EXECUTE FUNCTION notify_entitlements();

-- +goose Down
DROP TRIGGER entitlements_setting_ceilings ON setting_ceilings;
DROP TRIGGER entitlements_settings ON settings;
DROP TRIGGER entitlements_group_policies ON group_policies;
DROP TRIGGER entitlements_policies ON policies;
DROP TRIGGER entitlements_identities ON identities;
DROP TRIGGER entitlements_external_groups ON external_groups;
DROP TRIGGER entitlements_group_external_links ON group_external_links;
DROP TRIGGER entitlements_group_members ON group_members;
DROP TRIGGER entitlements_group_parents ON group_parents;
DROP TRIGGER entitlements_groups ON groups;
DROP FUNCTION notify_entitlements();
