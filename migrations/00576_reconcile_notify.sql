-- +goose Up
-- The reconcile loop runs at once on a change to a template, a catalogue, a
-- registry, a data grant or an igloo's own settings, data and secrets too (spec
-- §12.5), not at its next minute. A pass writes none of these tables unless it
-- corrects something, so it cannot keep waking itself. FOR EACH ROW, so a
-- statement that touches nothing stays quiet.
CREATE TRIGGER entitlements_templates AFTER INSERT OR UPDATE OR DELETE ON templates
    FOR EACH ROW EXECUTE FUNCTION notify_entitlements();
CREATE TRIGGER entitlements_runtimes AFTER INSERT OR UPDATE OR DELETE ON runtimes
    FOR EACH ROW EXECUTE FUNCTION notify_entitlements();
CREATE TRIGGER entitlements_data_sources AFTER INSERT OR UPDATE OR DELETE ON data_sources
    FOR EACH ROW EXECUTE FUNCTION notify_entitlements();
CREATE TRIGGER entitlements_data_access_grants AFTER INSERT OR UPDATE OR DELETE ON data_access_grants
    FOR EACH ROW EXECUTE FUNCTION notify_entitlements();
CREATE TRIGGER entitlements_egress_sets AFTER INSERT OR UPDATE OR DELETE ON egress_sets
    FOR EACH ROW EXECUTE FUNCTION notify_entitlements();
CREATE TRIGGER entitlements_ca_bundles AFTER INSERT OR UPDATE OR DELETE ON ca_bundles
    FOR EACH ROW EXECUTE FUNCTION notify_entitlements();
CREATE TRIGGER entitlements_package_registries AFTER INSERT OR UPDATE OR DELETE ON package_registries
    FOR EACH ROW EXECUTE FUNCTION notify_entitlements();
CREATE TRIGGER entitlements_package_profiles AFTER INSERT OR UPDATE OR DELETE ON package_profiles
    FOR EACH ROW EXECUTE FUNCTION notify_entitlements();
CREATE TRIGGER entitlements_ai_providers AFTER INSERT OR UPDATE OR DELETE ON ai_providers
    FOR EACH ROW EXECUTE FUNCTION notify_entitlements();
CREATE TRIGGER entitlements_code_quality_profiles AFTER INSERT OR UPDATE OR DELETE ON code_quality_profiles
    FOR EACH ROW EXECUTE FUNCTION notify_entitlements();
CREATE TRIGGER entitlements_secrets_catalog AFTER INSERT OR UPDATE OR DELETE ON secrets_catalog
    FOR EACH ROW EXECUTE FUNCTION notify_entitlements();
CREATE TRIGGER entitlements_personal_secrets AFTER INSERT OR UPDATE OR DELETE ON personal_secrets
    FOR EACH ROW EXECUTE FUNCTION notify_entitlements();
-- An attachment's status is written by every pass: only what the owner chose counts.
CREATE TRIGGER entitlements_data_attachments AFTER INSERT OR DELETE OR UPDATE OF mode ON data_attachments
    FOR EACH ROW EXECUTE FUNCTION notify_entitlements();
CREATE TRIGGER entitlements_igloo_settings AFTER UPDATE OF settings_json ON igloos
    FOR EACH ROW WHEN (OLD.settings_json IS DISTINCT FROM NEW.settings_json) EXECUTE FUNCTION notify_entitlements();

-- +goose Down
DROP TRIGGER entitlements_igloo_settings ON igloos;
DROP TRIGGER entitlements_data_attachments ON data_attachments;
DROP TRIGGER entitlements_personal_secrets ON personal_secrets;
DROP TRIGGER entitlements_secrets_catalog ON secrets_catalog;
DROP TRIGGER entitlements_code_quality_profiles ON code_quality_profiles;
DROP TRIGGER entitlements_ai_providers ON ai_providers;
DROP TRIGGER entitlements_package_profiles ON package_profiles;
DROP TRIGGER entitlements_package_registries ON package_registries;
DROP TRIGGER entitlements_ca_bundles ON ca_bundles;
DROP TRIGGER entitlements_egress_sets ON egress_sets;
DROP TRIGGER entitlements_data_access_grants ON data_access_grants;
DROP TRIGGER entitlements_data_sources ON data_sources;
DROP TRIGGER entitlements_runtimes ON runtimes;
DROP TRIGGER entitlements_templates ON templates;
