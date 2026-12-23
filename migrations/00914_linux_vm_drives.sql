-- Network drives in igloos that are Linux virtual machines (spec §8.5, §12.18).

-- +goose Up
-- The agent of a virtual machine signs in to a file server itself, and root in the
-- machine can read what it signs in with. So igloos.had_admin is now kept for
-- Linux virtual machines too. Nobody wrote down which of today's had root before.
CREATE OR REPLACE TRIGGER igloo_had_admin BEFORE UPDATE OF settings_json ON igloos FOR EACH ROW
    WHEN (OLD.workspace_kind IN ('vm_linux', 'vm_windows') AND OLD.settings_json->'features.sudo' = 'true') EXECUTE FUNCTION igloo_had_admin();
UPDATE igloos SET had_admin = true WHERE workspace_kind = 'vm_linux';

-- +goose Down
CREATE OR REPLACE TRIGGER igloo_had_admin BEFORE UPDATE OF settings_json ON igloos FOR EACH ROW
    WHEN (OLD.workspace_kind = 'vm_windows' AND OLD.settings_json->'features.sudo' = 'true') EXECUTE FUNCTION igloo_had_admin();
