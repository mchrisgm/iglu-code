-- +goose Up
-- When a person was suspended, so their igloos can be deleted after
-- identity.suspended_delete_days (spec §4), and when a template version was
-- blocked, so igloos on it get igloos.blocked_template_grace_days (§12.7).
-- Empty means not known: nothing is deleted or stopped on that account.
ALTER TABLE users ADD COLUMN suspended_at timestamptz;
UPDATE users SET suspended_at = now() WHERE status = 'suspended';

ALTER TABLE templates ADD COLUMN blocked_at timestamptz;
UPDATE templates SET blocked_at = now() WHERE status = 'blocked';

-- +goose Down
ALTER TABLE templates DROP COLUMN blocked_at;
ALTER TABLE users DROP COLUMN suspended_at;
