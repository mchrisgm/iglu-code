-- name: InsertJob :one
INSERT INTO jobs (igloo_id, owner_id, name, type, argv_json, notebook_path, params_json, workdir, env_json, schedule_cron, tz, starts_on, ends_on,
    timeout_minutes, concurrency, after_run, notify_on, output_files, enabled, next_run_at)
VALUES (@igloo_id, @owner_id, @name, @type, @argv_json, @notebook_path, @params_json, @workdir, @env_json, @schedule_cron, @tz, @starts_on, @ends_on,
    @timeout_minutes, @concurrency, @after_run, @notify_on, @output_files, @enabled, @next_run_at)
RETURNING *;

-- name: CopyJobs :exec
-- A duplicate gets its source's jobs, turned off (spec §25.1).
INSERT INTO jobs (igloo_id, owner_id, name, type, argv_json, notebook_path, params_json, workdir, env_json, schedule_cron, tz, starts_on, ends_on,
    timeout_minutes, concurrency, after_run, notify_on, output_files, enabled)
SELECT @to_igloo::uuid, j.owner_id, j.name, j.type, j.argv_json, j.notebook_path, j.params_json, j.workdir, j.env_json, j.schedule_cron, j.tz, j.starts_on, j.ends_on,
    j.timeout_minutes, j.concurrency, j.after_run, j.notify_on, j.output_files, false
FROM jobs j WHERE j.igloo_id = @from_igloo;

-- name: UpdateJob :one
UPDATE jobs SET name = @name, type = @type, argv_json = @argv_json, notebook_path = @notebook_path, params_json = @params_json, workdir = @workdir,
    env_json = @env_json, schedule_cron = @schedule_cron, tz = @tz, starts_on = @starts_on, ends_on = @ends_on, timeout_minutes = @timeout_minutes,
    concurrency = @concurrency, after_run = @after_run, notify_on = @notify_on, output_files = @output_files, enabled = @enabled,
    next_run_at = @next_run_at, updated_at = now()
WHERE id = @id
RETURNING *;

-- name: JobByID :one
SELECT * FROM jobs WHERE id = @id;

-- name: JobByIDForUpdate :one
SELECT * FROM jobs WHERE id = @id FOR UPDATE;

-- name: DeleteJob :execrows
-- Its runs go with it, so 0 rows means that a legal hold on one of its owner's
-- igloos keeps them.
DELETE FROM jobs j WHERE j.id = @id AND NOT EXISTS (SELECT 1 FROM igloos h WHERE h.owner_id = j.owner_id AND h.legal_hold);

-- name: JobsOnHold :one
-- Whether an igloo has jobs that a legal hold on any of its owner's igloos keeps.
SELECT EXISTS (SELECT 1 FROM jobs j JOIN igloos h ON h.owner_id = j.owner_id AND h.legal_hold WHERE j.igloo_id = @igloo_id);

-- name: JobsOfIgloo :many
-- An igloo's jobs, each with the run that is going, or else its last.
SELECT sqlc.embed(jobs), last.id AS last_id, coalesce(last.status, '') AS last_status, coalesce(last.reason, '') AS last_reason,
    last.exit_code AS last_exit_code, last.queued_at AS last_queued_at, last.ended_at AS last_ended_at
FROM jobs
LEFT JOIN LATERAL (
    (SELECT * FROM job_runs r WHERE r.job_id = jobs.id AND r.ended_at IS NULL ORDER BY r.queued_at, r.id LIMIT 1)
    UNION ALL (SELECT * FROM job_runs r WHERE r.job_id = jobs.id AND r.ended_at IS NOT NULL ORDER BY r.queued_at DESC, r.id LIMIT 1)
    ORDER BY ended_at NULLS FIRST LIMIT 1) last ON true
WHERE jobs.igloo_id = @igloo_id ORDER BY lower(jobs.name);

-- name: JobsOfOwner :many
-- Every job of a person's igloos, each with its igloo and the run that is
-- going, or else its last.
SELECT sqlc.embed(jobs), igloos.name AS igloo_name, igloos.status AS igloo_status, last.id AS last_id, coalesce(last.status, '') AS last_status,
    coalesce(last.reason, '') AS last_reason, last.exit_code AS last_exit_code, last.queued_at AS last_queued_at, last.ended_at AS last_ended_at
FROM jobs JOIN igloos ON igloos.id = jobs.igloo_id
LEFT JOIN LATERAL (
    (SELECT * FROM job_runs r WHERE r.job_id = jobs.id AND r.ended_at IS NULL ORDER BY r.queued_at, r.id LIMIT 1)
    UNION ALL (SELECT * FROM job_runs r WHERE r.job_id = jobs.id AND r.ended_at IS NOT NULL ORDER BY r.queued_at DESC, r.id LIMIT 1)
    ORDER BY ended_at NULLS FIRST LIMIT 1) last ON true
WHERE jobs.owner_id = @owner_id AND igloos.status <> 'deleting' ORDER BY jobs.next_run_at NULLS LAST, lower(jobs.name), jobs.id;

-- name: CountSchedulesOf :one
-- jobs.max_schedules counts the schedules a person keeps switched on.
SELECT count(*) FROM jobs WHERE owner_id = @owner_id AND schedule_cron <> '' AND enabled AND id <> @besides;

-- name: DueJobs :many
SELECT * FROM jobs WHERE enabled AND next_run_at <= @now ORDER BY next_run_at LIMIT 200;

-- name: SetJobNextRun :exec
UPDATE jobs SET next_run_at = @next_run_at WHERE id = @id AND schedule_cron = @schedule_cron AND tz = @tz;

-- name: InsertJobRun :one
-- A schedule's time that another server has recorded already is no row.
INSERT INTO job_runs (job_id, igloo_id, owner_id, status, reason, trigger, due_at, igloo_was, ended_at, settled_at)
VALUES (@job_id, @igloo_id, @owner_id, @status, @reason, @trigger, @due_at, @igloo_was, @ended_at, @ended_at)
ON CONFLICT (job_id, due_at) WHERE due_at IS NOT NULL DO NOTHING
RETURNING *;

-- name: JobRunByID :one
SELECT * FROM job_runs WHERE id = @id;

-- name: RunsOfJob :many
-- What has not ended comes first: a schedule quicker than its job records many
-- skipped runs after the one that is going.
SELECT * FROM job_runs WHERE job_id = @job_id ORDER BY (ended_at IS NULL) DESC, queued_at DESC, id LIMIT @max_rows;

-- name: OpenJobRuns :many
-- Every run that has not ended, oldest first, with its job and its igloo, and
-- whether any igloo of its owner is on legal hold.
SELECT sqlc.embed(job_runs), sqlc.embed(jobs), sqlc.embed(igloos), users.status AS owner_status,
    EXISTS (SELECT 1 FROM igloos h WHERE h.legal_hold AND h.owner_id = job_runs.owner_id) AS on_hold
FROM job_runs JOIN jobs ON jobs.id = job_runs.job_id JOIN igloos ON igloos.id = job_runs.igloo_id JOIN users ON users.id = job_runs.owner_id
WHERE job_runs.ended_at IS NULL ORDER BY job_runs.queued_at, job_runs.id;

-- name: OpenRunsOfIgloo :many
-- An igloo's runs that have not ended: they are activity (spec §23.3), and
-- Finish asks about them (§12.8).
SELECT job_runs.id, job_runs.job_id, job_runs.status, job_runs.started_at, jobs.name
FROM job_runs JOIN jobs ON jobs.id = job_runs.job_id
WHERE job_runs.igloo_id = @igloo_id AND job_runs.ended_at IS NULL ORDER BY job_runs.queued_at, job_runs.id;

-- name: OpenRunsOfJob :many
SELECT * FROM job_runs WHERE job_id = @job_id AND ended_at IS NULL ORDER BY queued_at, id;

-- name: IglooHasRuns :one
SELECT EXISTS (SELECT 1 FROM job_runs WHERE igloo_id = @igloo_id AND ended_at IS NULL);

-- name: OpenRunCounts :many
-- How many runs each igloo has going, for cards and the live console.
SELECT igloo_id, count(*)::int AS runs FROM job_runs WHERE ended_at IS NULL AND igloo_id = ANY(@igloos::uuid[]) GROUP BY igloo_id;

-- name: SetRunWaiting :exec
UPDATE job_runs SET status = 'queued', reason = @reason WHERE id = @id AND status IN ('queued', 'starting') AND (reason <> @reason OR status <> 'queued');

-- name: SetRunIglooAsked :exec
UPDATE job_runs SET start_asked_at = @at, reason = @reason WHERE id = @id AND ended_at IS NULL;

-- name: StartIsForRun :one
-- Whether an igloo waits for capacity on its jobs' account, and this run is
-- the last that needs it.
SELECT (EXISTS (SELECT 1 FROM job_runs a WHERE a.igloo_id = @igloo_id AND a.start_asked_at IS NOT NULL AND (a.ended_at IS NULL OR a.settled_at IS NULL))
    AND NOT EXISTS (SELECT 1 FROM job_runs o WHERE o.igloo_id = @igloo_id AND o.ended_at IS NULL AND o.id <> @id))::boolean AS last_one;

-- name: SetRunSent :execrows
-- About to be sent to the agent, which starts it once however often it is
-- asked. Never to an igloo that is being quarantined: that cuts the network
-- first, and freezes the jobs it finds after.
UPDATE job_runs SET status = 'starting', reason = '', sent_at = coalesce(sent_at, @at), log_ref = @log_ref
WHERE job_runs.id = @id AND job_runs.status IN ('queued', 'starting') AND EXISTS (SELECT 1 FROM igloos WHERE igloos.id = job_runs.igloo_id AND igloos.network_cut_at IS NULL);

-- name: SetRunBeat :one
-- The agent says the run is going. Only the igloo it runs in may say so.
UPDATE job_runs SET status = 'running', reason = '', started_at = coalesce(started_at, @at), heartbeat_at = @at
WHERE id = @id AND igloo_id = @igloo_id AND ended_at IS NULL
RETURNING *;

-- name: EndJobRun :one
UPDATE job_runs SET status = @status, reason = @reason, exit_code = @exit_code, output_files_json = @output_files_json, ended_at = @at,
    settled_at = coalesce(settled_at, CASE WHEN started_at IS NULL AND start_asked_at IS NULL THEN @at::timestamptz END)
WHERE id = @id AND ended_at IS NULL
RETURNING *;

-- name: UnsettledRuns :many
-- Ended runs whose igloo has no other run going, last ended first: the first
-- of an igloo's says what happens to it now (spec §23.3, after-run).
SELECT sqlc.embed(job_runs), jobs.after_run, jobs.name FROM job_runs JOIN jobs ON jobs.id = job_runs.job_id
WHERE job_runs.ended_at IS NOT NULL AND job_runs.settled_at IS NULL
    AND NOT EXISTS (SELECT 1 FROM job_runs o WHERE o.igloo_id = job_runs.igloo_id AND o.ended_at IS NULL)
ORDER BY job_runs.igloo_id, job_runs.ended_at DESC;

-- name: SettleRunsOfIgloo :exec
UPDATE job_runs SET settled_at = @at WHERE igloo_id = @igloo_id AND ended_at IS NOT NULL AND settled_at IS NULL;

-- name: SettleOpenRunsOfIgloo :exec
-- Whatever becomes of its runs, the igloo is not to be saved, stopped or
-- kept for them: someone is finishing it.
UPDATE job_runs SET settled_at = @at WHERE igloo_id = @igloo_id AND settled_at IS NULL;

-- name: PruneJobRuns :execrows
-- Never the runs of an igloo on legal hold, or of its owner's other igloos.
DELETE FROM job_runs WHERE ended_at < @before AND settled_at IS NOT NULL
    AND NOT EXISTS (SELECT 1 FROM igloos h WHERE h.legal_hold AND h.owner_id = job_runs.owner_id);

-- name: JobEvidence :one
-- An igloo's jobs and their runs, for its forensic bundle (spec §15.2).
SELECT jsonb_build_object(
    'jobs', (SELECT coalesce(jsonb_agg(to_jsonb(j) ORDER BY j.created_at, j.id), '[]') FROM jobs j WHERE j.igloo_id = @igloo_id),
    'runs', (SELECT coalesce(jsonb_agg(to_jsonb(r) ORDER BY r.queued_at DESC, r.id), '[]') FROM job_runs r WHERE r.igloo_id = @igloo_id))::jsonb AS evidence;

-- name: SetFinishAfterJobs :execrows
UPDATE igloos SET finish_after_jobs = @finish_after_jobs WHERE id = @id AND status = 'running';

-- name: ClearFinishAfterJobs :exec
UPDATE igloos SET finish_after_jobs = NULL WHERE id = @id;

-- name: IgloosToFinish :many
-- Igloos whose owner asked to finish once their jobs have, and they have.
SELECT * FROM igloos WHERE finish_after_jobs IS NOT NULL
    AND NOT EXISTS (SELECT 1 FROM job_runs r WHERE r.igloo_id = igloos.id AND r.ended_at IS NULL);
