-- +goose Up
-- Hosted sites check their viewers again at once on any relevant change (spec
-- §24.6). Group, policy and grant changes are already announced (00019); these
-- are the other ways a viewer can lose a site. FOR EACH ROW where a statement
-- can touch nothing, so expiry clean-ups stay quiet.
CREATE TRIGGER entitlements_sessions AFTER DELETE ON sessions
    FOR EACH ROW EXECUTE FUNCTION notify_entitlements();
CREATE TRIGGER entitlements_user_status AFTER UPDATE OF status ON users
    FOR EACH ROW WHEN (OLD.status IS DISTINCT FROM NEW.status) EXECUTE FUNCTION notify_entitlements();
CREATE TRIGGER entitlements_project_members AFTER INSERT OR DELETE ON project_members
    FOR EACH ROW EXECUTE FUNCTION notify_entitlements();
CREATE TRIGGER entitlements_barriers AFTER INSERT OR UPDATE OR DELETE ON barriers
    FOR EACH ROW EXECUTE FUNCTION notify_entitlements();
CREATE TRIGGER entitlements_barrier_sides AFTER INSERT OR UPDATE OR DELETE ON barrier_sides
    FOR EACH ROW EXECUTE FUNCTION notify_entitlements();
CREATE TRIGGER entitlements_barrier_crossings AFTER INSERT OR UPDATE OR DELETE ON barrier_crossings
    FOR EACH ROW EXECUTE FUNCTION notify_entitlements();

-- +goose Down
DROP TRIGGER entitlements_barrier_crossings ON barrier_crossings;
DROP TRIGGER entitlements_barrier_sides ON barrier_sides;
DROP TRIGGER entitlements_barriers ON barriers;
DROP TRIGGER entitlements_project_members ON project_members;
DROP TRIGGER entitlements_user_status ON users;
DROP TRIGGER entitlements_sessions ON sessions;
