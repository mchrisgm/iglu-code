-- +goose Up
-- Signing in again from a session renews it (spec §4.1): its row gets the new
-- cookie's hash, and what the person opened with it follows. "was" keeps the
-- hashes it had before, for a server that holds one in an open connection.
-- Expand only: an older server still replaces the row.
ALTER TABLE sessions ADD COLUMN was bytea[] NOT NULL DEFAULT '{}';
ALTER TABLE workspace_tickets DROP CONSTRAINT workspace_tickets_session_hash_fkey,
    ADD FOREIGN KEY (session_hash) REFERENCES sessions (id_hash) ON UPDATE CASCADE ON DELETE CASCADE;
ALTER TABLE workspace_sessions DROP CONSTRAINT workspace_sessions_session_hash_fkey,
    ADD FOREIGN KEY (session_hash) REFERENCES sessions (id_hash) ON UPDATE CASCADE ON DELETE CASCADE;
ALTER TABLE data_session_credentials DROP CONSTRAINT data_session_credentials_session_hash_fkey,
    ADD FOREIGN KEY (session_hash) REFERENCES sessions (id_hash) ON UPDATE CASCADE ON DELETE CASCADE;
ALTER TABLE site_tickets DROP CONSTRAINT site_tickets_session_hash_fkey,
    ADD FOREIGN KEY (session_hash) REFERENCES sessions (id_hash) ON UPDATE CASCADE ON DELETE CASCADE;
ALTER TABLE site_sessions DROP CONSTRAINT site_sessions_session_hash_fkey,
    ADD FOREIGN KEY (session_hash) REFERENCES sessions (id_hash) ON UPDATE CASCADE ON DELETE CASCADE;
-- What is open is checked again at once, as when a session ends (00557).
CREATE OR REPLACE TRIGGER entitlements_sessions AFTER DELETE OR UPDATE OF id_hash ON sessions
    FOR EACH ROW EXECUTE FUNCTION notify_entitlements();

-- +goose Down
CREATE OR REPLACE TRIGGER entitlements_sessions AFTER DELETE ON sessions
    FOR EACH ROW EXECUTE FUNCTION notify_entitlements();
ALTER TABLE workspace_tickets DROP CONSTRAINT workspace_tickets_session_hash_fkey,
    ADD FOREIGN KEY (session_hash) REFERENCES sessions (id_hash) ON DELETE CASCADE;
ALTER TABLE workspace_sessions DROP CONSTRAINT workspace_sessions_session_hash_fkey,
    ADD FOREIGN KEY (session_hash) REFERENCES sessions (id_hash) ON DELETE CASCADE;
ALTER TABLE data_session_credentials DROP CONSTRAINT data_session_credentials_session_hash_fkey,
    ADD FOREIGN KEY (session_hash) REFERENCES sessions (id_hash) ON DELETE CASCADE;
ALTER TABLE site_tickets DROP CONSTRAINT site_tickets_session_hash_fkey,
    ADD FOREIGN KEY (session_hash) REFERENCES sessions (id_hash) ON DELETE CASCADE;
ALTER TABLE site_sessions DROP CONSTRAINT site_sessions_session_hash_fkey,
    ADD FOREIGN KEY (session_hash) REFERENCES sessions (id_hash) ON DELETE CASCADE;
ALTER TABLE sessions DROP COLUMN was;
