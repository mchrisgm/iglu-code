-- +goose Up
-- Timed notices already sent (spec §22): one row per subject and stage, such
-- as 'role_assignment:<id>/7d', claimed in the same transaction as the notice
-- so each goes out once however many instances run the reminder pass.
CREATE TABLE notification_reminders (
    key     text        PRIMARY KEY CHECK (length(key) BETWEEN 1 AND 200),
    sent_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE notification_reminders;
