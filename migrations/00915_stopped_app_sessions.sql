-- App sessions whose igloo stopped (spec §12.15, §20).

-- +goose Up
-- When an igloo stops, the app sessions in it end and are audited. The row now
-- stays until it expires, so the open tab can still say that the igloo stopped
-- and offer to start it. It never lets anyone into the igloo again. Expand only:
-- an older server deletes the row, as before.
ALTER TABLE workspace_sessions ADD COLUMN ended_at timestamptz;
CREATE OR REPLACE TRIGGER ended AFTER DELETE ON workspace_sessions FOR EACH ROW
    WHEN (OLD.ended_at IS NULL) EXECUTE FUNCTION workspace_session_ended();
CREATE TRIGGER stopped AFTER UPDATE OF ended_at ON workspace_sessions FOR EACH ROW
    WHEN (OLD.ended_at IS NULL) EXECUTE FUNCTION workspace_session_ended();

-- +goose Down
DROP TRIGGER stopped ON workspace_sessions;
CREATE OR REPLACE TRIGGER ended AFTER DELETE ON workspace_sessions FOR EACH ROW EXECUTE FUNCTION workspace_session_ended();
ALTER TABLE workspace_sessions DROP COLUMN ended_at;
