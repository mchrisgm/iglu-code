-- +goose Up
-- The refresh task stamps every account four times an hour. Only whose account
-- it is and whether it counts change what somebody may do (member_groups_of).
DROP TRIGGER entitlements_identities ON identities;
CREATE TRIGGER entitlements_identities AFTER INSERT OR UPDATE OF user_id, status OR DELETE OR TRUNCATE ON identities
    FOR EACH STATEMENT EXECUTE FUNCTION notify_entitlements();

-- +goose Down
DROP TRIGGER entitlements_identities ON identities;
CREATE TRIGGER entitlements_identities AFTER INSERT OR UPDATE OR DELETE OR TRUNCATE ON identities
    FOR EACH STATEMENT EXECUTE FUNCTION notify_entitlements();
