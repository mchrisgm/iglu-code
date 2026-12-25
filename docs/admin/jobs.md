# Jobs

A job runs a command or a notebook in someone's igloo without their browser open: when they
ask, or on a schedule (spec §23). People make them on the igloo's **Jobs** tab and see all of
theirs under **My jobs**. This page is about what you decide for them.

## Who may run jobs

Four fields of a policy decide. A group with no policy that sets them has no jobs.

| Field | What it does |
|---|---|
| **Jobs** (`jobs.jobs`) | `off`, `run_now` (only when asked) or `scheduled` (also on a schedule). |
| **Jobs at once** (`jobs.max_concurrent_jobs`) | How many of a person's jobs run at the same time, over all their igloos. More wait. |
| **Longest job** (`jobs.max_job_runtime_hours`) | The most time a job's owner may give one run. |
| **Schedules** (`jobs.max_schedules`) | How many schedules a person may have switched on. |

Jobs at 0 at once, or 0 hours, is the same as `off`, and the tab says so. Two settings apply
to everyone, under **Settings → Jobs**: `jobs.missed_run_grace_minutes` and
`jobs.log_retention_days`.

A job has no permissions of its own. It runs as `dev` with the igloo's network, data sources,
registries and secrets, so what the igloo may reach is what its jobs may reach. This includes
nights: someone with `scheduled` can have an igloo start, work and stop while nobody watches.

A policy that is narrowed takes effect at the next run. A run that is no longer allowed is
listed as skipped with the reason, and a job's time limit is cut to the policy's.

## How a run goes

1. Every 10 seconds one Iglu server looks for schedules that are due and makes a run for each.
   A time Iglu missed runs once, late, within `jobs.missed_run_grace_minutes` (60 unless
   changed). Later than that, it is recorded as skipped.
2. A saved or stopped igloo is started for the run, through the same admission as a person's
   own start: quotas, capacity, the queue and freezes all apply, and the audit event says
   `reason: job`. A quarantined, archived or deleted igloo, or one whose owner is suspended,
   has its run skipped.
3. The agent starts the program in a systemd unit of its own, `iglu-job-<run>`, with the run's
   time limit and at most 90% of the igloo's memory. It is handed over as a program and a list
   of arguments. No shell reads them. In a [Windows igloo](windows-igloos.md#jobs-sites-and-tunnels) it runs with the same limits as the igloo's user.
4. The agent reports the start, a heartbeat every 30 seconds, and the end. A run nobody has
   heard of for 10 minutes is recorded as failed.
5. When the igloo's last job ends, the igloo goes back to how it was, stays, or is saved and
   stopped, as the job says. It is left running if its owner used it meanwhile.

A running job counts as use: an igloo is not stopped for being idle under it.

Times follow the job's own time zone. On the night the clocks skip or repeat an hour, a job
set for a time in that hour still runs exactly once.

## Logs and output files

A run's output is written in the igloo, in `.iglu/jobs/<run>.log` in the user's folder. Iglu keeps no
copy. The job's page reads the last 10 MB through the agent, with the igloo's secrets masked,
so the igloo must be running. Files a run made are listed with their sizes; taking one out of
the igloo follows [Downloads](downloads.md), and so does the log.

Runs and their logs go after `jobs.log_retention_days` (30 unless changed), except for an
owner with an igloo on legal hold, whose runs stay. Such an owner cannot delete a job either,
only switch it off. For the same reason their other igloos that have jobs cannot be deleted or
transferred while the hold lasts, and Iglu's own clean-up leaves them alone.

## What you can see and stop

- **The live console** has a **Running jobs** column. Choose an igloo to read a job's log under
  **Logs inside the igloo**, with a reason; its owner is told.
- With `igloos.control` for the owner you can open the igloo's page, see its jobs and runs, and
  cancel a run after signing in again. You can't read a run's output there, or make, change or
  run someone's job.
- A quarantine freezes every job where it stands, as evidence. The
  [forensic bundle](operations.md) holds the igloo's jobs, their runs and their logs.
- An emergency stop, a freeze and suspending someone stop their jobs from starting.
- Everything is audited, as `job.create`, `job.change`, `job.delete`, `job.run`, `job.finish`
  and `job.cancel` ([audit events](../audit-events.md)). The events name the program, never its
  arguments, parameters or variables.

## If jobs do not run

| What the run or tab says | What to do |
|---|---|
| Your policies do not allow jobs. | Set **Jobs** in a policy of one of the person's groups. |
| Your policies allow jobs, but none at once or for no time. | Raise **Jobs at once** and **Longest job** in the same policy. |
| Waiting for capacity to start the igloo | The cluster or the team's quota is full: see [Capacity](capacity.md). |
| The igloo was made before Iglu ran jobs. | Its template has an agent from before jobs. Publish a rebuilt version, and the owner moves the igloo to it. |
| The igloo said nothing about the job for 10 minutes. | The agent stopped or cannot reach Iglu: see the igloo's agent log in the live console. |
| Iglu was not running when it was due. | The server was down for longer than the grace time. |

A notebook job needs papermill, which the `python-data` template has, and a Windows template made `--with python`.
