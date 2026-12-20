-- +goose Up
-- The runtime catalogue (spec §12.22): the language and tool versions
-- igloos may install from Iglu's runtime store. A version is offered to
-- igloos once published (published_at), and while current or supported.
CREATE TABLE runtimes (
    lang              text        NOT NULL CHECK (lang ~ '^[a-z][a-z0-9-]{0,31}$'),
    version           text        NOT NULL CHECK (version ~ '^[0-9A-Za-z][0-9A-Za-z.+_-]{0,63}$'),
    status            text        NOT NULL DEFAULT 'supported' CHECK (status IN ('current', 'supported', 'deprecated', 'blocked')),
    artifact_ref      text        NOT NULL DEFAULT '',
    sha256            text        NOT NULL DEFAULT '' CHECK (sha256 = '' OR sha256 ~ '^[0-9a-f]{64}$'),
    signature_ok      boolean     NOT NULL DEFAULT false,
    eol_date          date,
    notes             text        NOT NULL DEFAULT '',
    published_at      timestamptz,
    published_by      uuid        REFERENCES users (id) ON DELETE SET NULL,
    change_request_id uuid,
    -- When it was first blocked: the grace period (runtimes.block_grace_days) counts from here.
    blocked_at        timestamptz,
    created_at        timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (lang, version)
);

-- The runtime versions installed in each igloo, and why (spec §27).
CREATE TABLE igloo_runtimes (
    igloo_id     uuid        NOT NULL REFERENCES igloos (id) ON DELETE CASCADE,
    lang         text        NOT NULL,
    version      text        NOT NULL,
    source       text        NOT NULL CHECK (source IN ('policy', 'repo', 'user')),
    installed_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (igloo_id, lang, version),
    FOREIGN KEY (lang, version) REFERENCES runtimes (lang, version)
);

-- +goose Down
DROP TABLE igloo_runtimes;
DROP TABLE runtimes;
