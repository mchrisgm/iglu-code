-- +goose Up
-- What the firm's directory (Microsoft Graph) says about a person: metering
-- falls back to the cost centre (spec §14) and approvals go to the manager
-- (§16). Written at every Microsoft sign-in and token refresh; NULL when the
-- directory says nothing or the person has no Microsoft account.
ALTER TABLE users
    ADD COLUMN department  text,
    ADD COLUMN job_title   text,
    ADD COLUMN cost_centre text,
    -- NULL also while the manager has never signed in to Iglu.
    ADD COLUMN manager_user_id uuid REFERENCES users (id) ON DELETE SET NULL,
    ADD CONSTRAINT users_manager_not_self CHECK (manager_user_id <> id);

-- +goose Down
ALTER TABLE users
    DROP COLUMN manager_user_id,
    DROP COLUMN cost_centre,
    DROP COLUMN job_title,
    DROP COLUMN department;
