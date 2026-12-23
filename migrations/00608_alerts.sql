-- +goose Up
-- Anomaly detection (spec §17): the rules, the alerts they raise, what is
-- normal for a person or a site, and the few signals nothing else records.

CREATE TABLE anomaly_rules (
    id               text             PRIMARY KEY CHECK (id ~ '^[a-z0-9][a-z0-9-]{0,62}[a-z0-9]$'),
    name             text             NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    description      text             NOT NULL DEFAULT '' CHECK (length(description) <= 500),
    -- What it measures; internal/alerts knows each one.
    signal           text             NOT NULL,
    condition_json   jsonb            NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(condition_json) = 'object'),
    window_minutes   integer          NOT NULL CHECK (window_minutes BETWEEN 1 AND 10080),
    threshold        double precision NOT NULL CHECK (threshold >= 0),
    severity         text             NOT NULL CHECK (severity IN ('low', 'medium', 'high', 'critical')),
    -- Empty is everyone. Groups named here cannot be deleted.
    scope_group_ids  uuid[]           NOT NULL DEFAULT '{}',
    exempt_group_ids uuid[]           NOT NULL DEFAULT '{}',
    actions          text[]           NOT NULL DEFAULT '{alert}'
        CHECK ('alert' = ANY(actions) AND actions <@ '{alert,notify_owner,stop,quarantine,freeze_user}'::text[]),
    cooldown_minutes integer          NOT NULL CHECK (cooldown_minutes BETWEEN 1 AND 43200),
    enabled          boolean          NOT NULL DEFAULT true,
    -- The spec's own rules can be turned off but not deleted.
    builtin          boolean          NOT NULL DEFAULT false,
    version          integer          NOT NULL DEFAULT 1,
    created_at       timestamptz      NOT NULL DEFAULT now(),
    updated_at       timestamptz      NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX anomaly_rules_name ON anomaly_rules (lower(name));

CREATE TABLE alerts (
    id              uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    -- No foreign key: an alert outlives its rule, so it keeps the name too.
    rule_id         text        NOT NULL,
    rule_name       text        NOT NULL,
    severity        text        NOT NULL CHECK (severity IN ('low', 'medium', 'high', 'critical')),
    -- Who and what it is about. subject_key is what a cooldown compares.
    user_id         uuid        REFERENCES users (id) ON DELETE SET NULL,
    igloo_id        uuid,
    subject_key     text        NOT NULL,
    subject_json    jsonb       NOT NULL,
    evidence_json   jsonb       NOT NULL,
    -- The newest thing the evidence counts: what was seen before is not
    -- counted, or raised, again.
    evidence_at     timestamptz NOT NULL,
    status          text        NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'acknowledged', 'resolved', 'false_positive')),
    status_at       timestamptz NOT NULL,
    status_by       uuid        REFERENCES users (id) ON DELETE SET NULL,
    assignee_id     uuid        REFERENCES users (id) ON DELETE SET NULL,
    count           integer     NOT NULL DEFAULT 1,
    first_at        timestamptz NOT NULL,
    last_at         timestamptz NOT NULL,
    resolution_note text        NOT NULL DEFAULT '' CHECK (length(resolution_note) <= 2000),
    -- [{action, status: waiting|pending|done|failed|cancelled, due_at, at, note}]
    actions_json    jsonb       NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(actions_json) = 'array'),
    -- One server at a time carries out an alert's actions, until this time.
    acting_until    timestamptz,
    -- Null until the people it is for were told.
    told_at         timestamptz,
    -- When the webhook is next tried; null when it needs no try.
    webhook_due_at  timestamptz,
    webhook_tries   integer     NOT NULL DEFAULT 0
);
CREATE INDEX alerts_subject ON alerts (rule_id, subject_key, first_at DESC);
CREATE INDEX alerts_first ON alerts (first_at DESC, id DESC);
CREATE INDEX alerts_igloo ON alerts (igloo_id, first_at);
CREATE INDEX alerts_user ON alerts (user_id);
CREATE INDEX alerts_untold ON alerts (first_at) WHERE told_at IS NULL;
CREATE INDEX alerts_to_act ON alerts (first_at) WHERE actions_json @> '[{"status": "pending"}]' OR actions_json @> '[{"status": "waiting"}]';
CREATE INDEX alerts_webhook ON alerts (webhook_due_at) WHERE webhook_due_at IS NOT NULL;
CREATE INDEX alerts_open ON alerts (severity) WHERE status IN ('open', 'acknowledged');

-- What is normal, worked out each night: the 95th percentile of the hours in
-- which there was anything (spec §17.2, §17.3).
CREATE TABLE baselines (
    signal      text             NOT NULL,
    subject     text             NOT NULL,
    p95         double precision NOT NULL,
    days        integer          NOT NULL,
    computed_at timestamptz      NOT NULL,
    PRIMARY KEY (signal, subject)
);

-- Sign-ins and refused ones, by the range they came from. A failed sign-in
-- names nobody, as in the audit log. Kept 90 days.
CREATE TABLE sign_in_events (
    id       bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    at       timestamptz NOT NULL,
    user_id  uuid        REFERENCES users (id) ON DELETE CASCADE,
    provider text        NOT NULL,
    outcome  text        NOT NULL CHECK (outcome IN ('success', 'failure', 'denied')),
    -- An IPv4 /16 or an IPv6 /32, and the country with a GeoIP file.
    network  text        NOT NULL,
    country  text        NOT NULL DEFAULT ''
);
CREATE INDEX sign_in_events_at ON sign_in_events (at);
CREATE INDEX sign_in_events_user ON sign_in_events (user_id, at);

-- The hours a person used an igloo in, kept 30 days and only while a rule
-- about hours is on.
CREATE TABLE active_hours (
    user_id uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    hour    timestamptz NOT NULL,
    PRIMARY KEY (user_id, hour)
);
CREATE INDEX active_hours_hour ON active_hours (hour);

-- The percentage of its GPUs an igloo used; null when nothing measured it.
ALTER TABLE usage_samples ADD COLUMN gpu_used real;
-- Whether the hook stopped the commit or only warned.
ALTER TABLE secret_scan_events ADD COLUMN blocked boolean NOT NULL DEFAULT false;
-- Since when an igloo that should be backed up has had no new backup.
ALTER TABLE igloos ADD COLUMN backup_gap_since timestamptz;
-- When an hour's sum last grew: its start says nothing about that.
ALTER TABLE data_usage ADD COLUMN updated_at timestamptz NOT NULL DEFAULT now();
ALTER TABLE site_request_hours ADD COLUMN updated_at timestamptz NOT NULL DEFAULT now();
-- The evaluator reads the last minutes of these, whoever they are about.
CREATE INDEX site_request_hours_hour ON site_request_hours (hour);
CREATE INDEX data_credential_issues_at ON data_credential_issues (issued_at);
CREATE INDEX git_credential_issues_at ON git_credential_issues (issued_at);
CREATE INDEX download_requests_created ON download_requests (created_at);

-- The built-in rules of spec §17.2.
INSERT INTO anomaly_rules (id, name, description, signal, condition_json, window_minutes, threshold, severity, actions, cooldown_minutes, enabled, builtin) VALUES
    ('crypto-mining', 'Possible crypto mining', 'An igloo works hard while nobody uses it and no job runs.',
        'cpu', '{"no_interactive": true, "no_job": true}', 30, 90, 'high', '{alert}', 60, true, true),
    ('mining-pool-access', 'Mining pool access', 'An igloo tried to reach a known crypto mining pool, whether or not the network let it.',
        'egress_host', '{"hosts": [".2miners.com", ".antpool.com", ".c3pool.com", ".c3pool.org", ".dwarfpool.com", ".ethermine.org", ".f2pool.com", ".flexpool.io", ".hashvault.pro", ".herominers.com", ".hiveon.net", ".kryptex.network", ".minergate.com", ".minexmr.com", ".moneroocean.stream", ".nanopool.org", ".nicehash.com", ".prohashing.com", ".supportxmr.com", ".unmineable.com", ".viabtc.com", ".woolypooly.com", ".xmrpool.eu", ".zpool.ca"]}',
        10, 0, 'critical', '{alert,quarantine}', 60, true, true),
    ('egress-spike', 'Egress volume spike', 'Someone''s igloos move far more data to and from the outside than usual.',
        'egress_bytes', '{"baseline_factor": 10}', 60, 5, 'high', '{alert}', 60, true, true),
    ('denied-storm', 'Denied-connection storm', 'An igloo keeps trying hosts the network refuses.',
        'egress_denied', '{}', 10, 50, 'medium', '{alert}', 60, true, true),
    ('bulk-data', 'Bulk data extraction', 'Someone reads far more than usual from a confidential or restricted data source.',
        'data_bytes', '{"baseline_factor": 3, "classifications": ["confidential", "restricted"]}', 60, 5, 'high', '{alert}', 60, true, true),
    ('data-credential-spike', 'Data credential spike', 'An igloo asks for data source credentials again and again.',
        'data_credentials', '{}', 10, 60, 'medium', '{alert}', 60, true, true),
    ('site-traffic-spike', 'Site traffic spike', 'A hosted site gets far more requests than usual, or answers too many of them with errors.',
        'site_traffic', '{"error_percent": 5}', 60, 10, 'medium', '{alert}', 60, true, true),
    ('gpu-idle', 'GPU idle while allocated', 'An igloo holds a GPU it does not use. Its owner is told first; if it stays idle, it is saved and stopped.',
        'gpu_idle', '{"stop_after_minutes": 120}', 60, 5, 'low', '{alert,notify_owner,stop}', 240, true, true),
    ('barrier-attempts', 'Information barrier attempts', 'Information barriers keep stopping the same person.',
        'barrier_attempts', '{}', 1440, 3, 'medium', '{alert}', 1440, true, true),
    ('team-quota-pressure', 'Team quota pressure', 'A team has used almost all of a pooled quota for an hour.',
        'quota_pressure', '{}', 60, 90, 'low', '{alert,notify_owner}', 1440, true, true),
    ('backup-gap', 'Backup coverage gap', 'An igloo that should be backed up has no recent backup.',
        'backup_gap', '{}', 60, 48, 'medium', '{alert}', 1440, true, true),
    ('credential-spike', 'Credential broker spike', 'An igloo asks for Git credentials again and again.',
        'git_credentials', '{}', 10, 30, 'medium', '{alert}', 60, true, true),
    ('login-anomalies', 'Login anomalies', 'Many failed sign-ins, or a sign-in from somewhere new for that person.',
        'sign_ins', '{"new_place": true}', 15, 5, 'medium', '{alert}', 60, true, true),
    ('download-pressure', 'Download pressure', 'Someone asks for many downloads, or a file held something a restricted pattern looks for.',
        'downloads', '{"patterns": ["card-number"]}', 60, 10, 'high', '{alert}', 60, true, true),
    ('secret-scan-blocks', 'Repeated secret-scan blocks', 'Secret scanning keeps stopping commits in the same igloo.',
        'secret_scan', '{}', 1440, 3, 'low', '{alert}', 1440, true, true),
    ('suspicious-command', 'Suspicious command', 'A recorded command holds a word that miners and attackers use. Only igloos with command audit on are covered.',
        'commands', '{"keywords": ["xmrig", "nc -e", "base64 -d | sh"]}', 10, 0, 'high', '{alert}', 60, true, true),
    ('out-of-hours', 'Out-of-hours activity', 'Someone works at night who never does. Off until you turn it on, because it records the hours people work.',
        'out_of_hours', '{"from_hour": 0, "to_hour": 5}', 60, 0, 'low', '{alert}', 1440, false, true);

-- +goose Down
DROP INDEX site_request_hours_hour;
DROP INDEX download_requests_created;
DROP INDEX git_credential_issues_at;
DROP INDEX data_credential_issues_at;
ALTER TABLE site_request_hours DROP COLUMN updated_at;
ALTER TABLE data_usage DROP COLUMN updated_at;
ALTER TABLE igloos DROP COLUMN backup_gap_since;
ALTER TABLE secret_scan_events DROP COLUMN blocked;
ALTER TABLE usage_samples DROP COLUMN gpu_used;
DROP TABLE active_hours;
DROP TABLE sign_in_events;
DROP TABLE baselines;
DROP TABLE alerts;
DROP TABLE anomaly_rules;
