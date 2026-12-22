-- +goose Up
-- A person's own editor settings, from their igloos (spec §26.1): the last
-- few versions, of which the newest goes into a new igloo.
CREATE TABLE user_settings_sync (
    id uuid PRIMARY KEY,
    user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    -- A JSON object of the files' text by path, sealed with IGLU_ENC_KEYS:
    -- people keep tokens in settings.json.
    files_enc bytea NOT NULL,
    extensions_json jsonb NOT NULL,
    -- igloos.settingsHash of both, to tell whether an igloo changed them.
    hash text NOT NULL,
    updated_at timestamptz NOT NULL,
    source_igloo_id uuid REFERENCES igloos (id) ON DELETE SET NULL
);
CREATE INDEX user_settings_sync_user_id ON user_settings_sync (user_id, updated_at DESC);
CREATE INDEX user_settings_sync_source_igloo_id ON user_settings_sync (source_igloo_id);

-- The repository a person's new igloos get their dotfiles from (spec §26.2).
CREATE TABLE user_dotfiles (
    user_id uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    provider text NOT NULL,
    repo text NOT NULL,
    script text NOT NULL,
    updated_at timestamptz NOT NULL
);

-- What an igloo has of its owner's settings and dotfiles, and what is still
-- to be done.
CREATE TABLE igloo_personal (
    igloo_id uuid PRIMARY KEY REFERENCES igloos (id) ON DELETE CASCADE,
    -- The settings the igloo and Iglu last agreed on. Null: Iglu has not
    -- looked yet. Empty: an old state came back, so what the igloo has now is
    -- not a change.
    saved_hash text,
    -- The person's extensions this igloo does not have: not installed yet,
    -- not allowed, or not installable. They stay on the person's list.
    missing_extensions text[] NOT NULL DEFAULT '{}',
    files_due boolean NOT NULL DEFAULT false,
    extensions_due boolean NOT NULL DEFAULT false,
    dotfiles_due boolean NOT NULL DEFAULT false,
    tries int NOT NULL DEFAULT 0,
    -- Why the last export did not work, so that it is said once.
    problem text NOT NULL DEFAULT '',
    exported_at timestamptz NOT NULL,
    -- One Iglu instance works on an igloo at a time, until then.
    busy_until timestamptz NOT NULL
);

-- +goose Down
DROP TABLE igloo_personal;
DROP TABLE user_dotfiles;
DROP TABLE user_settings_sync;
