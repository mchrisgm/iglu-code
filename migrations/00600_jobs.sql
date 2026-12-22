-- +goose Up
-- Scheduled and long-running jobs (spec §23): what a person asks an igloo of
-- theirs to run, and each run of it. Expand only.
CREATE TABLE jobs (
    id              uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    igloo_id        uuid        NOT NULL REFERENCES igloos (id) ON DELETE CASCADE,
    owner_id        uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name            text        NOT NULL CHECK (char_length(name) BETWEEN 1 AND 80),
    type            text        NOT NULL CHECK (type IN ('run_now', 'scheduled', 'notebook')),
    -- A program and its arguments, never a shell line; a notebook job has a
    -- notebook under the work folder and its parameters instead.
    argv_json       jsonb,
    notebook_path   text,
    params_json     jsonb       NOT NULL DEFAULT '{}',
    workdir         text        NOT NULL,
    env_json        jsonb       NOT NULL DEFAULT '{}',
    schedule_cron   text        NOT NULL DEFAULT '',
    tz              text        NOT NULL DEFAULT 'UTC',
    -- The first and last day it runs on, in tz.
    starts_on       date,
    ends_on         date,
    timeout_minutes integer     NOT NULL CHECK (timeout_minutes > 0),
    concurrency     text        NOT NULL DEFAULT 'skip' CHECK (concurrency IN ('skip', 'queue')),
    after_run       text        NOT NULL DEFAULT 'return_to_previous' CHECK (after_run IN ('keep_running', 'return_to_previous', 'save_and_stop')),
    notify_on       text[]      NOT NULL DEFAULT '{failure}' CHECK (notify_on <@ ARRAY['success', 'failure']),
    -- Patterns, relative to the job's folder, of the files its runs list.
    output_files    text[]      NOT NULL DEFAULT '{}',
    enabled         boolean     NOT NULL DEFAULT true,
    -- When it runs next; NULL with no schedule, or none left.
    next_run_at     timestamptz,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    CHECK ((type = 'notebook') = (notebook_path IS NOT NULL)),
    CHECK ((type = 'notebook') = (argv_json IS NULL)),
    CHECK (type <> 'scheduled' OR schedule_cron <> ''),
    CHECK (type <> 'run_now' OR schedule_cron = '')
);
CREATE UNIQUE INDEX jobs_name ON jobs (igloo_id, lower(name));
CREATE INDEX jobs_owner ON jobs (owner_id);
CREATE INDEX jobs_due ON jobs (next_run_at) WHERE enabled AND next_run_at IS NOT NULL;

CREATE TABLE job_runs (
    id                uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    job_id            uuid        NOT NULL REFERENCES jobs (id) ON DELETE CASCADE,
    igloo_id          uuid        NOT NULL REFERENCES igloos (id) ON DELETE CASCADE,
    owner_id          uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    status            text        NOT NULL DEFAULT 'queued'
        CHECK (status IN ('queued', 'starting', 'running', 'succeeded', 'failed', 'timed_out', 'cancelled', 'skipped')),
    -- Why it waits, was skipped, was cancelled or failed.
    reason            text        NOT NULL DEFAULT '',
    trigger           text        NOT NULL CHECK (trigger IN ('manual', 'schedule', 'api')),
    -- The time of the schedule it is for.
    due_at            timestamptz,
    queued_at         timestamptz NOT NULL DEFAULT now(),
    started_at        timestamptz,
    ended_at          timestamptz,
    exit_code         integer,
    -- The log's path in the igloo; Iglu keeps no copy (spec §23.3).
    log_ref           text        NOT NULL DEFAULT '',
    output_files_json jsonb       NOT NULL DEFAULT '[]',
    heartbeat_at      timestamptz,
    -- The igloo's status when the run was asked for, and when Iglu asked for
    -- the igloo to start for it: what "return to previous" goes back to.
    igloo_was         text        NOT NULL,
    start_asked_at    timestamptz,
    -- When the job was last sent to the igloo's agent.
    sent_at           timestamptz,
    -- When what the job wants done afterwards was done, or needed nothing.
    settled_at        timestamptz,
    CHECK ((ended_at IS NOT NULL) = (status IN ('succeeded', 'failed', 'timed_out', 'cancelled', 'skipped')))
);
-- One run for each time of a schedule, however many servers look.
CREATE UNIQUE INDEX job_runs_due ON job_runs (job_id, due_at) WHERE due_at IS NOT NULL;
CREATE INDEX job_runs_history ON job_runs (job_id, queued_at DESC);
CREATE INDEX job_runs_open ON job_runs (igloo_id) WHERE ended_at IS NULL OR settled_at IS NULL;
CREATE INDEX job_runs_going ON job_runs (job_id, queued_at) WHERE ended_at IS NULL;
CREATE INDEX job_runs_owner ON job_runs (owner_id);

-- "Keep running until jobs finish" (spec §12.8): the Finish to do then.
ALTER TABLE igloos ADD COLUMN finish_after_jobs jsonb;

-- Jobs are found by name (spec §29.2), like everything else a person owns.
-- +goose StatementBegin
CREATE FUNCTION search_job() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN PERFORM search_drop('job', OLD.id::text); RETURN NULL; END IF;
    PERFORM search_put('job', NEW.id::text, NEW.owner_id, NULL, NULL, NEW.name,
        CASE NEW.type WHEN 'scheduled' THEN 'Scheduled job' WHEN 'notebook' THEN 'Notebook job' ELSE 'Job' END,
        concat_ws(' ', NEW.notebook_path, NEW.argv_json ->> 0));
    RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE TRIGGER search_index AFTER INSERT OR DELETE ON jobs FOR EACH ROW EXECUTE FUNCTION search_job();
CREATE TRIGGER search_index_update AFTER UPDATE OF owner_id, name, type, notebook_path, argv_json ON jobs FOR EACH ROW EXECUTE FUNCTION search_job();

-- +goose Down
DELETE FROM search_index WHERE object_type = 'job';
ALTER TABLE igloos DROP COLUMN finish_after_jobs;
DROP TABLE job_runs;
DROP TABLE jobs;
DROP FUNCTION search_job();
