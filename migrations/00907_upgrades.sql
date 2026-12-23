-- +goose Up
-- Staged rollouts of the agent that came with Iglu (spec §15.4): 5% of the
-- igloos, then 25%, then all of them. One is under way at a time; it stays so at
-- 100%, for the igloos that were stopped, until the next one starts.
CREATE TABLE agent_rollouts (
    version       text        PRIMARY KEY,
    stage         smallint    NOT NULL DEFAULT 5 CHECK (stage IN (5, 25, 100)),
    started_at    timestamptz NOT NULL DEFAULT now(),
    started_by    uuid        REFERENCES users (id) ON DELETE SET NULL,
    stage_at      timestamptz NOT NULL DEFAULT now(),
    paused_reason text        NOT NULL DEFAULT '',
    paused_at     timestamptz, -- set when Iglu paused it, not a person
    completed_at  timestamptz
);
CREATE UNIQUE INDEX agent_rollouts_one ON agent_rollouts ((true)) WHERE completed_at IS NULL;

-- The igloos a rollout reached. ok stays null until the new agent answered,
-- or did not in time.
CREATE TABLE agent_rollout_igloos (
    version      text        NOT NULL REFERENCES agent_rollouts (version) ON DELETE CASCADE,
    igloo_id     uuid        NOT NULL REFERENCES igloos (id) ON DELETE CASCADE,
    from_version text        NOT NULL,
    at           timestamptz NOT NULL DEFAULT now(),
    ok           boolean,
    error        text        NOT NULL DEFAULT '',
    PRIMARY KEY (version, igloo_id)
);

-- What the igloo's agent can do (internal/agentapi), as it last said; 0 is one
-- from before agents said it.
ALTER TABLE igloos ADD COLUMN agent_protocol integer NOT NULL DEFAULT 0;

-- The iglu-hostd that runs on a node, and why the last update of it failed.
ALTER TABLE capacity_nodes
    ADD COLUMN hostd_version text NOT NULL DEFAULT '',
    ADD COLUMN hostd_error   text NOT NULL DEFAULT '';

-- A rollout that Iglu paused waits for an admin (spec §15.4, §17.2).
INSERT INTO anomaly_rules (id, name, description, signal, condition_json, window_minutes, threshold, severity, actions, cooldown_minutes, enabled, builtin) VALUES
    ('agent-rollout-paused', 'Agent rollout paused', 'New agents did not work in more than 2% of the igloos they reached, so the rollout stopped.',
        'agent_rollout', '{}', 60, 0, 'high', '{alert}', 60, true, true);

-- +goose Down
DELETE FROM anomaly_rules WHERE id = 'agent-rollout-paused';
ALTER TABLE capacity_nodes DROP COLUMN hostd_version, DROP COLUMN hostd_error;
ALTER TABLE igloos DROP COLUMN agent_protocol;
DROP TABLE agent_rollout_igloos;
DROP TABLE agent_rollouts;
