-- +goose Up
-- Staged patch rollouts (spec §12.22, §27): publishing a newer patch of a
-- release line some igloos use rolls it out to 5%, then 25%, then all of
-- them, each stage after runtimes.rollout_stage_hours, pausing above 2%
-- failures. A newer patch of the same line ends the older rollout.
CREATE TABLE runtime_rollouts (
    lang          text        NOT NULL,
    version       text        NOT NULL,
    stage         integer     NOT NULL DEFAULT 5 CHECK (stage IN (5, 25, 100)),
    started_at    timestamptz NOT NULL DEFAULT now(),
    stage_at      timestamptz NOT NULL DEFAULT now(),
    paused_reason text        NOT NULL DEFAULT '',
    completed_at  timestamptz,
    PRIMARY KEY (lang, version),
    FOREIGN KEY (lang, version) REFERENCES runtimes (lang, version) ON DELETE CASCADE
);

-- Each igloo a rollout reached: the patch it replaced, and whether it took.
-- The replaced patch is taken out at the igloo's next Finish.
CREATE TABLE runtime_rollout_igloos (
    lang         text        NOT NULL,
    version      text        NOT NULL,
    igloo_id     uuid        NOT NULL REFERENCES igloos (id) ON DELETE CASCADE,
    from_version text        NOT NULL,
    ok           boolean     NOT NULL,
    error        text        NOT NULL DEFAULT '',
    at           timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (lang, version, igloo_id),
    FOREIGN KEY (lang, version) REFERENCES runtime_rollouts (lang, version) ON DELETE CASCADE
);

-- +goose Down
DROP TABLE runtime_rollout_igloos;
DROP TABLE runtime_rollouts;
