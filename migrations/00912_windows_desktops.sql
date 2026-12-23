-- Windows igloos and their desktop in the browser (spec §12.18).

-- +goose Up
-- The password of a Windows igloo's own user, which nobody ever sees, and the
-- SHA-256 of the certificate that its remote desktop service shows. The agent
-- is given a new password at each start.
CREATE TABLE vm_credentials (
    igloo_id    uuid        PRIMARY KEY REFERENCES igloos (id) ON DELETE CASCADE,
    secret_enc  bytea       NOT NULL,
    cert_sha256 text        NOT NULL,
    rotated_at  timestamptz NOT NULL
);

-- Whether the user of a Windows igloo was an administrator of it before, or of
-- the one that its disk was copied from. What they installed then may still read
-- what is kept in it, so no shared account goes there again.
ALTER TABLE igloos ADD COLUMN had_admin boolean NOT NULL DEFAULT false;
-- +goose StatementBegin
CREATE FUNCTION igloo_had_admin() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    NEW.had_admin := true;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER igloo_had_admin BEFORE UPDATE OF settings_json ON igloos FOR EACH ROW
    WHEN (OLD.workspace_kind = 'vm_windows' AND OLD.settings_json->'features.sudo' = 'true') EXECUTE FUNCTION igloo_had_admin();

-- An open desktop is a row of tunnels too, checked, killed, metered and kept in
-- the same way.
ALTER TABLE tunnels DROP CONSTRAINT tunnels_kind_check,
    ADD CONSTRAINT tunnels_kind_check CHECK (kind IN ('tunnel', 'ssh', 'desktop'));

-- The desktops that were recorded (audit.session_recording): one row for each
-- file that guacd wrote. The id is the tunnel's.
CREATE TABLE desktop_sessions (
    id         uuid        PRIMARY KEY,
    -- No foreign key: the record outlives the igloo, so its name is here too.
    igloo_id   uuid        NOT NULL,
    igloo_name text        NOT NULL,
    -- Whose igloo it was, and who used it: the same person, or support staff.
    owner_id   uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    user_id    uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    started_at timestamptz NOT NULL,
    ended_at   timestamptz,
    bytes      bigint      NOT NULL DEFAULT 0,
    -- The whole path: the folder in the settings may change later.
    file       text        NOT NULL
);
CREATE INDEX desktop_sessions_igloo ON desktop_sessions (igloo_id, started_at DESC);
CREATE INDEX desktop_sessions_owner ON desktop_sessions (owner_id, started_at DESC);
CREATE INDEX desktop_sessions_user ON desktop_sessions (user_id);
CREATE INDEX desktop_sessions_started ON desktop_sessions (started_at DESC);

-- Recordings whose row is gone, by whatever way: the file goes next.
CREATE TABLE desktop_files_gone (
    file  text        PRIMARY KEY,
    since timestamptz NOT NULL DEFAULT now()
);
-- +goose StatementBegin
CREATE FUNCTION desktop_file_gone() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO desktop_files_gone (file) VALUES (OLD.file) ON CONFLICT DO NOTHING;
    RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE TRIGGER desktop_file_gone AFTER DELETE ON desktop_sessions FOR EACH ROW EXECUTE FUNCTION desktop_file_gone();

-- +goose Down
DROP TABLE desktop_sessions;
DROP FUNCTION desktop_file_gone;
DROP TABLE desktop_files_gone;
DELETE FROM tunnels WHERE kind = 'desktop';
ALTER TABLE tunnels DROP CONSTRAINT tunnels_kind_check,
    ADD CONSTRAINT tunnels_kind_check CHECK (kind IN ('tunnel', 'ssh'));
DROP TRIGGER igloo_had_admin ON igloos;
DROP FUNCTION igloo_had_admin;
ALTER TABLE igloos DROP COLUMN had_admin;
DROP TABLE vm_credentials;
