-- +goose Up
-- What a server acts on at once besides changes of entitlements (00019):
-- a site that is served, or no longer, and what ends somebody's open
-- connections. Every server hears it, whichever made the change (spec
-- §15.3). A row's own changes only, so a sweep that finds nothing is silent.
-- +goose StatementBegin
CREATE FUNCTION notify_change() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM pg_notify('iglu_changes', TG_TABLE_NAME);
    RETURN NULL;
END
$$;
-- +goose StatementEnd
CREATE TRIGGER change_cli_tokens AFTER UPDATE OF revoked_at ON cli_tokens
    FOR EACH ROW EXECUTE FUNCTION notify_change();
CREATE TRIGGER change_ssh_keys AFTER DELETE ON ssh_keys
    FOR EACH ROW EXECUTE FUNCTION notify_change();
CREATE TRIGGER change_role_assignments AFTER INSERT OR UPDATE OR DELETE ON role_assignments
    FOR EACH ROW EXECUTE FUNCTION notify_change();
CREATE TRIGGER change_roles AFTER UPDATE ON roles
    FOR EACH ROW EXECUTE FUNCTION notify_change();
CREATE TRIGGER change_role_parents AFTER INSERT OR DELETE ON role_parents
    FOR EACH ROW EXECUTE FUNCTION notify_change();
CREATE TRIGGER change_support_sessions AFTER DELETE ON support_sessions
    FOR EACH ROW EXECUTE FUNCTION notify_change();
CREATE TRIGGER change_tunnels AFTER UPDATE OF killed_at ON tunnels
    FOR EACH ROW EXECUTE FUNCTION notify_change();
CREATE TRIGGER change_igloos AFTER UPDATE OF status, network_cut_at, owner_id ON igloos
    FOR EACH ROW WHEN (OLD.owner_id IS DISTINCT FROM NEW.owner_id OR OLD.network_cut_at IS DISTINCT FROM NEW.network_cut_at
        OR OLD.status IS DISTINCT FROM NEW.status AND NEW.status = 'quarantined')
    EXECUTE FUNCTION notify_change();
CREATE TRIGGER change_site_names AFTER INSERT OR UPDATE OR DELETE ON site_names
    FOR EACH ROW EXECUTE FUNCTION notify_change();
CREATE TRIGGER change_sites_made AFTER INSERT ON sites
    FOR EACH ROW EXECUTE FUNCTION notify_change();
-- Not for what a health check only counts.
CREATE TRIGGER change_sites AFTER UPDATE ON sites
    FOR EACH ROW WHEN (to_jsonb(OLD) - '{health_failures,updated_at,warned_at}'::text[] IS DISTINCT FROM to_jsonb(NEW) - '{health_failures,updated_at,warned_at}'::text[])
    EXECUTE FUNCTION notify_change();

-- +goose Down
DROP TRIGGER change_sites ON sites;
DROP TRIGGER change_sites_made ON sites;
DROP TRIGGER change_site_names ON site_names;
DROP TRIGGER change_igloos ON igloos;
DROP TRIGGER change_tunnels ON tunnels;
DROP TRIGGER change_support_sessions ON support_sessions;
DROP TRIGGER change_role_parents ON role_parents;
DROP TRIGGER change_roles ON roles;
DROP TRIGGER change_role_assignments ON role_assignments;
DROP TRIGGER change_ssh_keys ON ssh_keys;
DROP TRIGGER change_cli_tokens ON cli_tokens;
DROP FUNCTION notify_change();
