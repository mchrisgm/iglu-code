-- +goose Up
-- The change number an emergency change was made under in ServiceNow, when
-- change_requests.require_ticket_ref asks for one (spec §13.5).
ALTER TABLE change_requests ADD COLUMN ticket_ref text NOT NULL DEFAULT '' CHECK (length(ticket_ref) <= 40);

-- +goose Down
ALTER TABLE change_requests DROP COLUMN ticket_ref;
