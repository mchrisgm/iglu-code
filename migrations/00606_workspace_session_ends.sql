-- +goose Up
-- Session auditing (spec §12.13): the end of an app session is audited with
-- its duration, address and browser, whatever ended it. A session row goes
-- with its igloo, sign-in or person, so the database itself keeps each end
-- until it is in the audit log. Expand only; while an older server runs beside
-- a newer one, an end it audits itself is audited twice.
ALTER TABLE workspace_sessions
    ADD COLUMN started_at timestamptz NOT NULL DEFAULT now(),
    ADD COLUMN client_ip  text        NOT NULL DEFAULT '',
    ADD COLUMN user_agent text        NOT NULL DEFAULT '';

CREATE TABLE workspace_session_ends (
    id         bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    -- No keys to users and igloos: they may be what ended it.
    user_id    uuid        NOT NULL,
    igloo_id   uuid        NOT NULL,
    app        text        NOT NULL,
    started_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    ended_at   timestamptz NOT NULL DEFAULT now(),
    client_ip  text        NOT NULL,
    user_agent text        NOT NULL,
    -- 'deleted' or 'stopped' for the igloo's sake; else it expired or its
    -- sign-in ended, which expires_at tells apart.
    reason     text        NOT NULL
);

-- +goose StatementBegin
CREATE FUNCTION workspace_session_ended() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO workspace_session_ends (user_id, igloo_id, app, started_at, expires_at, client_ip, user_agent, reason)
    SELECT OLD.user_id, OLD.igloo_id, OLD.app, OLD.started_at, OLD.expires_at, OLD.client_ip, OLD.user_agent,
        CASE WHEN i.id IS NULL THEN 'deleted' WHEN i.status IN ('stopping', 'stopped', 'saved', 'archived', 'quarantined', 'deleting') THEN 'stopped' ELSE '' END
    FROM (SELECT) AS one LEFT JOIN igloos i ON i.id = OLD.igloo_id;
    RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE TRIGGER ended AFTER DELETE ON workspace_sessions FOR EACH ROW EXECUTE FUNCTION workspace_session_ended();

-- +goose Down
DROP TRIGGER ended ON workspace_sessions;
DROP FUNCTION workspace_session_ended;
DROP TABLE workspace_session_ends;
ALTER TABLE workspace_sessions DROP COLUMN user_agent, DROP COLUMN client_ip, DROP COLUMN started_at;
