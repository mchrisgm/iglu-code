import { useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { Link, useOutletContext, useSearchParams } from 'react-router'
import { ApiError, getText, readStream, sendJSON, type Me } from '../api/client'
import { Button, ButtonLink, Dialog, EmptyState, ErrorState, Skeleton, StatusBadge, TextField, Time } from '../components'
import { dateFormat } from '../time'
import { line } from './hostingView'
import { bytesText } from './iglooPageView'
import { JobEditor } from './JobEditor'
import { afterRuns, commandText, daysText, draftOf, formOf, going, inWork, jobTarget, lastText, logView, nextText, notifyText, runWords, stateOf, whenText, type Form as JobForm, type Job, type JobLimits, type JobRun } from './jobsView'
import { highlight, splitLines, type LogLine } from './liveLogs'
import { jobStart, type IglooSetup } from './repoSetupView'
import { StepUp } from './StepUp'
import { useWatched, type Watched } from './useWatched'
import './downloads.css'
import './jobs.css'
import './live.css'

export type IglooJobs = { jobs: Job[]; limits: JobLimits }

const when = dateFormat({ dateStyle: 'medium', timeStyle: 'short' }).format

/** How soon a page of jobs looks again: often while a run goes on. */
export const watchJobs = (jobs: Job[]) => (jobs.some((j) => going(j.last_run?.status)) ? 3000 : 30_000)

/**
 * The igloo page's Jobs tab (spec §23.4): its jobs, and for the one chosen
 * its run history, logs and outputs. Which job and run are in the address, so
 * a notice links to them.
 */
export function JobsTab({ iglooId, setup, owner, running, downloads, loaded, open, onOpened }: { iglooId: string; setup?: IglooSetup; owner: boolean; running: boolean; downloads: string; loaded: Watched<IglooJobs>; open?: string; onOpened: () => void }) {
  const [params, setParams] = useSearchParams()
  const [editing, setEditing] = useState<{ job?: Job; start?: Partial<JobForm> }>()
  const [asked, setAsked] = useState<Job>()
  const [refused, setRefused] = useState('')
  const { data, error, reload } = loaded
  const show = (job?: string, run?: string) => setParams({ tab: 'jobs', ...(job && { job }), ...(run && { run }) })
  const act = useJobActions(reload, (r) => show(r.job_id, r.id))
  // An editor's Run now link (spec §12.20) asks before it runs anything.
  useEffect(() => {
    if (!open || !data) return
    const target = jobTarget(open, data.jobs, data.limits)
    if (typeof target === 'string') {
      setRefused(target)
      onOpened()
    } else setAsked(target)
  }, [open, !data])

  if (!data) {
    return error ? (
      <ErrorState title="Unable to load the igloo’s jobs" onRetry={reload}>
        {error.detail || 'Check your connection and try again.'}
      </ErrorState>
    ) : (
      <Skeleton label="Loading the igloo’s jobs" lines={6} />
    )
  }
  const { jobs, limits } = data
  const off = limits.jobs === 'off'
  const chosen = jobs.find((j) => j.id === params.get('job'))
  // A job its repository suggests stays a suggestion until the igloo has one of its name.
  const suggestions = owner && !off ? (setup?.jobs.filter((x) => !jobs.some((j) => j.name === x.name)) ?? []) : []
  return (
    <div className="jobs" data-tour="igloo-jobs">
      {off && <p className="notice">{limits.why} Jobs saved before are kept, but don’t run.</p>}
      {(refused || act.problem) && (
        <p className="notice notice--error" role="alert">
          {act.problem || refused}
        </p>
      )}
      {params.get('job') && !chosen ? (
        <EmptyState title="No such job" action={<Button onClick={() => show()}>See this igloo’s jobs</Button>}>
          It may have been deleted.
        </EmptyState>
      ) : chosen ? (
        <JobDetails key={chosen.id} job={chosen} owner={owner} off={off} running={running} downloads={downloads} act={act} run={params.get('run') ?? undefined} onRun={(r) => show(chosen.id, r)} onBack={() => show()} onEdit={() => setEditing({ job: chosen })} onChanged={reload} />
      ) : (
        <section aria-labelledby="jobs-title" className="jobs__section">
          <div className="igloo-page__section-head">
            <h2 id="jobs-title">Jobs</h2>
            {owner && !off && jobs.length > 0 && (
              <Button icon="plus" onClick={() => setEditing({})} data-tour="job-new">
                New job
              </Button>
            )}
          </div>
          {jobs.length === 0 ? (
            <EmptyState
              title="No jobs yet"
              action={
                owner && (
                  <Button variant="primary" icon="plus" onClick={() => setEditing({})} data-tour="job-new">
                    New job
                  </Button>
                )
              }
            >
              A job runs a command or a notebook here without your browser open{limits.jobs === 'scheduled' ? ', now or on a schedule' : ''}. It can use everything this igloo can.
            </EmptyState>
          ) : (
            <ul className="rows" aria-label="This igloo’s jobs">
              {jobs.map((j) => (
                <JobRow key={j.id} job={j} to={`?tab=jobs&job=${j.id}`} act={act} canRun={owner && !off} />
              ))}
            </ul>
          )}
          {setup && suggestions.length > 0 && (
            <>
              <h3 id="suggested-jobs-title">Suggested by {setup.repo}</h3>
              <ul className="rows" aria-labelledby="suggested-jobs-title" data-tour="jobs-suggested">
                {suggestions.map((j) => (
                  <li key={j.name} className="rows__split">
                    <div>
                      <span className="rows__title">{j.name}</span>
                      <span className="rows__meta">
                        <code className="jobs__command">{line(j.run)}</code>
                      </span>
                    </div>
                    <Button icon="plus" onClick={() => setEditing({ start: jobStart(j, setup) })}>
                      Add suggested job
                      <span className="visually-hidden"> {j.name}</span>
                    </Button>
                  </li>
                ))}
              </ul>
            </>
          )}
        </section>
      )}
      {editing && (
        <JobEditor
          iglooId={iglooId}
          running={running}
          limits={limits}
          job={editing.job}
          start={editing.start}
          onClose={() => setEditing(undefined)}
          onSaved={(j) => {
            setEditing(undefined)
            reload()
            show(j.id)
          }}
        />
      )}
      {asked && (
        <Dialog
          open
          onClose={() => (setAsked(undefined), onOpened())}
          title={`Run ${asked.name} now?`}
          footer={
            <>
              <Button onClick={() => (setAsked(undefined), onOpened())}>Cancel</Button>
              <Button
                variant="primary"
                icon="play"
                onClick={() => {
                  act.run(asked)
                  setAsked(undefined)
                  onOpened()
                }}
              >
                Run now
              </Button>
            </>
          }
        >
          <p>
            <code className="jobs__command">{commandText(asked)}</code>
          </p>
          {!running && <p>The igloo is started for it.</p>}
        </Dialog>
      )}
      {act.dialogs}
    </div>
  )
}

export type JobActions = {
  /** What is on its way: "run:<job>" or "cancel:<job>". */
  busy: string
  problem: string
  run: (j: Job) => void
  /** Asks first: a program that is stopped cannot go on from where it was. */
  cancel: (j: Job, run?: string) => void
  dialogs: ReactNode
}

/** Running and cancelling, the same on every page that lists jobs. */
export function useJobActions(changed: () => void, started?: (r: JobRun) => void): JobActions {
  const [busy, setBusy] = useState('')
  const [problem, setProblem] = useState('')
  const [cancelling, setCancelling] = useState<{ job: Job; run?: string }>()
  const [askSignIn, setAskSignIn] = useState(false)
  const send = <T,>(key: string, path: string, body: unknown, done?: (t: T) => void) => {
    setBusy(key)
    setProblem('')
    sendJSON<T>('POST', path, body)
      .then(done, (e: unknown) => {
        if (e instanceof ApiError && e.code === 'step_up_required') return setAskSignIn(true)
        setProblem((e instanceof ApiError && e.detail) || 'Unable to do that. Check your connection and try again.')
      })
      .finally(() => {
        setBusy('')
        changed()
      })
  }
  return {
    busy,
    problem,
    run: (j) => send<JobRun>(`run:${j.id}`, `/api/jobs/${j.id}/run`, undefined, started),
    cancel: (job, run) => setCancelling({ job, run }),
    dialogs: (
      <>
        {cancelling && (
          <Dialog
            open
            onClose={() => setCancelling(undefined)}
            title={`Cancel the run of ${cancelling.job.name}?`}
            footer={
              <>
                <Button onClick={() => setCancelling(undefined)}>Keep it running</Button>
                <Button
                  variant="danger"
                  onClick={() => {
                    send(`cancel:${cancelling.job.id}`, `/api/jobs/${cancelling.job.id}/cancel`, { run: cancelling.run })
                    setCancelling(undefined)
                  }}
                  data-tour="job-cancel-confirm"
                >
                  Cancel the run
                </Button>
              </>
            }
          >
            <p>Its program is stopped. Files it has written stay as they are.</p>
          </Dialog>
        )}
        <StepUp open={askSignIn} onClose={() => setAskSignIn(false)} />
      </>
    ),
  }
}

/** One job in a list: what and when it runs, how it last went, and its Run now or Cancel. */
export function JobRow({ job: j, to, act, canRun, igloo }: { job: Job; to: string; act: JobActions; canRun: boolean; igloo?: ReactNode }) {
  const last = j.last_run
  const next = nextText(j)
  return (
    <li className="rows__split" data-tour="job-row">
      <div>
        <div className="rows__title">
          <Link to={to} className="rows__long">
            {j.name}
          </Link>
          {last ? <StatusBadge tone={stateOf(last.status).tone}>{stateOf(last.status).label}</StatusBadge> : <span className="jobs__never">{lastText(j)}</span>}
        </div>
        <span className="rows__meta">
          {igloo}
          <span>{whenText(j)}</span>
          {next && <span>Next: {next}</span>}
          {last?.reason && <span>{last.reason}</span>}
          {last?.ended_at && !last.reason && (
            <span>
              Last ended <Time at={last.ended_at}>{when(new Date(last.ended_at))}</Time>
            </span>
          )}
        </span>
      </div>
      <RunButtons job={j} act={act} canRun={canRun} />
    </li>
  )
}

function RunButtons({ job: j, act, canRun, primary }: { job: Job; act: JobActions; canRun: boolean; primary?: boolean }) {
  const open = going(j.last_run?.status)
  return (
    <div className="page__actions">
      {open && (
        <Button icon="stop" loading={act.busy === `cancel:${j.id}`} onClick={() => act.cancel(j)} data-tour="job-cancel">
          Cancel run<span className="visually-hidden"> of {j.name}</span>
        </Button>
      )}
      {canRun && (!open || j.concurrency === 'queue') && (
        <Button variant={primary ? 'primary' : 'secondary'} icon="play" loading={act.busy === `run:${j.id}`} onClick={() => act.run(j)} data-tour="job-run">
          Run now<span className="visually-hidden"> ({j.name})</span>
        </Button>
      )}
    </div>
  )
}

type DetailsProps = {
  job: Job
  owner: boolean
  off: boolean
  running: boolean
  downloads: string
  act: JobActions
  run?: string
  onRun: (run?: string) => void
  onBack: () => void
  onEdit: () => void
  onChanged: () => void
}

function JobDetails({ job: j, owner, off, running, downloads, act, run, onRun, onBack, onEdit, onChanged }: DetailsProps) {
  const [deleting, setDeleting] = useState(false)
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState('')
  const change = (fn: () => Promise<unknown>, done?: () => void) => {
    setBusy(true)
    setProblem('')
    fn()
      .then(done, (e: unknown) => setProblem((e instanceof ApiError && e.detail) || 'Unable to do that. Check your connection and try again.'))
      .finally(() => {
        setBusy(false)
        onChanged()
      })
  }
  // The draft is sent whole; the form's own reading of the job keeps every field.
  const toggle = () => change(() => sendJSON('PATCH', `/api/jobs/${j.id}`, { ...draftOf(formOf({ tz: j.tz, max_hours: 0 } as JobLimits, j)), enabled: !j.enabled }))
  const facts: [string, ReactNode][] = [
    [j.type === 'notebook' ? 'Notebook' : 'Command', <code key="c">{commandText(j)}</code>],
    ...(Object.keys(j.params).length > 0 ? ([['Parameters', Object.entries(j.params).map(([k, v]) => `${k} = ${String(v)}`).join(', ')]] as [string, ReactNode][]) : []),
    ['Runs', [whenText(j), daysText(j)].filter(Boolean).join('. ')],
    ...(j.next_run_at ? ([['Next run', nextText(j)]] as [string, ReactNode][]) : []),
    ['Working folder', <code key="w">{j.workdir}</code>],
    ['Stopped after', `${j.timeout_minutes} minutes`],
    ['Afterwards', afterRuns[j.after_run]],
    ['Notifies you', notifyText(j.notify_on)],
  ]
  return (
    <section aria-labelledby="job-title" className="jobs__section" data-tour="job-page">
      <Link to="?tab=jobs" className="page__back jobs__back">
        All jobs in this igloo
      </Link>
      <div className="igloo-page__section-head">
        <h2 id="job-title" className="rows__long">
          {j.name}
        </h2>
        <div className="page__actions">
          <RunButtons job={j} act={act} canRun={owner && !off} primary />
          {owner && !off && (
            <Button onClick={onEdit} data-tour="job-edit">
              Edit
            </Button>
          )}
          {owner && !off && j.cron && (
            <Button loading={busy} onClick={toggle} data-tour="job-switch">
              {j.enabled ? 'Switch schedule off' : 'Switch schedule on'}
            </Button>
          )}
          {owner && (
            <Button variant="ghost" onClick={() => setDeleting(true)} data-tour="job-delete">
              Delete
            </Button>
          )}
        </div>
      </div>
      {problem && (
        <p className="notice notice--error" role="alert">
          {problem}
        </p>
      )}
      <dl className="facts">
        {facts.map(([k, v]) => (
          <div key={k} className="jobs__fact">
            <dt>{k}</dt>
            <dd>{v}</dd>
          </div>
        ))}
      </dl>
      <History job={j} owner={owner} running={running} downloads={downloads} open={run} onOpen={onRun} act={act} />
      {deleting && (
        <Dialog
          open
          onClose={() => setDeleting(false)}
          title={`Delete ${j.name}?`}
          footer={
            <>
              <Button onClick={() => setDeleting(false)}>Keep it</Button>
              <Button variant="danger" loading={busy} onClick={() => change(() => sendJSON('DELETE', `/api/jobs/${j.id}`), onBack)} data-tour="job-delete-confirm">
                Delete job
              </Button>
            </>
          }
        >
          <p>The job and its run history go, and this can’t be undone. The files its runs wrote stay in the igloo.</p>
          {problem && (
            <p className="notice notice--error" role="alert">
              {problem}
            </p>
          )}
        </Dialog>
      )}
    </section>
  )
}

/** Rows of history shown before the rest is asked for. */
const firstRuns = 10

/** A job's runs, newest first, each opening to its outputs and log (spec §23.4). */
function History({ job, owner, running, downloads, open, onOpen, act }: { job: Job; owner: boolean; running: boolean; downloads: string; open?: string; onOpen: (run?: string) => void; act: JobActions }) {
  const { data, error, reload } = useWatched<{ runs: JobRun[] }>(`/api/jobs/${job.id}/runs`, (d) => (d.runs.some((r) => going(r.status)) ? 3000 : 30_000))
  const [all, setAll] = useState(false)
  // The job's own list hears of a new or ended run first.
  useEffect(() => reload(), [job.last_run?.id, job.last_run?.status])
  const runs = data?.runs ?? []
  const shown = all || runs.findIndex((r) => r.id === open) >= firstRuns ? runs : runs.slice(0, firstRuns)
  return (
    <>
      <h3>Run history</h3>
      {!data ? (
        error ? (
          <ErrorState title="Unable to load the runs" onRetry={reload}>
            Check your connection and try again.
          </ErrorState>
        ) : (
          <Skeleton label="Loading the runs" lines={4} />
        )
      ) : runs.length === 0 ? (
        <p className="igloo-page__muted">It has not run yet.</p>
      ) : (
        <ol className="rows" aria-label={`Runs of ${job.name}, newest first`}>
          {shown.map((r) => (
            <RunRow key={r.id} run={r} job={job} owner={owner} running={running} downloads={downloads} open={r.id === open} onToggle={() => onOpen(r.id === open ? undefined : r.id)} act={act} />
          ))}
        </ol>
      )}
      {shown.length < runs.length && (
        <Button variant="ghost" className="jobs__back" onClick={() => setAll(true)}>
          Show all {runs.length} runs
        </Button>
      )}
    </>
  )
}

function RunRow({ run: r, job, owner, running, downloads, open, onToggle, act }: { run: JobRun; job: Job; owner: boolean; running: boolean; downloads: string; open: boolean; onToggle: () => void; act: JobActions }) {
  const at = r.started_at ?? r.due_at ?? r.queued_at
  const seen = !!r.started_at
  const id = `run-${r.id}`
  return (
    <li data-tour="job-run-row">
      <div className="jobs__run">
        <div className="rows__title">
          <StatusBadge tone={stateOf(r.status).tone}>{stateOf(r.status).label}</StatusBadge>
          <Time at={at} exact>
            {when(new Date(at))}
          </Time>
        </div>
        <span className="rows__meta">
          {runWords(r).map((w) => (
            <span key={w}>{w}</span>
          ))}
          {r.outputs.length > 0 && <span>{r.outputs.length === 1 ? '1 file' : `${r.outputs.length} files`}</span>}
        </span>
        <div className="page__actions">
          {going(r.status) && (
            <Button variant="ghost" onClick={() => act.cancel(job, r.id)}>
              Cancel<span className="visually-hidden"> the run of {when(new Date(at))}</span>
            </Button>
          )}
          {seen && (
            <Button variant="ghost" aria-expanded={open} aria-controls={id} onClick={onToggle} data-tour="job-run-open">
              {open ? 'Hide' : 'Log and files'}
              <span className="visually-hidden"> of the run of {when(new Date(at))}</span>
            </Button>
          )}
        </div>
      </div>
      {r.reason && <p className="jobs__reason">{r.reason}</p>}
      {open && seen && (
        <div id={id} className="jobs__open">
          {r.outputs.length > 0 && <Outputs run={r} downloads={downloads} />}
          {owner ? <RunLog key={String(going(r.status))} path={`/api/job-runs/${r.id}/log`} live={going(r.status)} running={running} downloads={downloads} /> : <p className="igloo-page__muted">Only the igloo’s owner reads its output here. With a reason, Workspace logs in the live console shows it.</p>}
        </div>
      )}
    </li>
  )
}

function Outputs({ run, downloads }: { run: JobRun; downloads: string }) {
  return (
    <section aria-label="Files" data-tour="job-outputs">
      <h4>Files</h4>
      <ul className="jobs__files">
        {run.outputs.map((f) => (
          <li key={f.path}>
            <code>{inWork(f.path)}</code> <span>{bytesText(f.bytes)}</span>
          </li>
        ))}
      </ul>
      <p className="igloo-page__muted">
        {downloads === 'off' ? 'Files can’t leave this igloo, so open them in it.' : <Link to="?tab=downloads">{downloads === 'on' ? 'Download them' : 'Ask to download them'}</Link>}
      </p>
    </section>
  )
}

// Colours and cursor moves a program writes for a terminal.
const ansi = new RegExp(String.raw`\u001b\[[0-9;?]*[A-Za-z]`, 'g')

/**
 * What a job's run or a setup step wrote, read from path: followed while it goes
 * on, whole once it has ended, with search (spec §23.3, §23.4, §11.1). downloads
 * is the igloo's download rule, where the log can be saved.
 */
export function RunLog({ path, live, running, downloads }: { path: string; live: boolean; running: boolean; downloads?: string }) {
  const [lines, setLines] = useState<string[]>()
  const [failed, setFailed] = useState<string>()
  const [attempt, setAttempt] = useState(0)
  const [q, setQ] = useState('')
  const [wrap, setWrap] = useState(false)
  const box = useRef<HTMLDivElement>(null)
  const atEnd = useRef(true)
  useEffect(() => {
    const ctl = new AbortController()
    setFailed(undefined)
    ;(async () => {
      try {
        if (!live) {
          const text = await getText(path)
          if (!ctl.signal.aborted) setLines(text.replace(ansi, '').replace(/\r?\n$/, '').split(/\r?\n/))
          return
        }
        // The server ends a stream after an hour. A new one starts with the
        // log's last lines, which take the place of those shown.
        for (; !ctl.signal.aborted; await new Promise((r) => setTimeout(r, 2000))) {
          const res = await readStream(`${path}/stream`, ctl.signal)
          const reader = res.body!.pipeThrough(new TextDecoderStream()).getReader()
          let rest = ''
          let shown: string[] = []
          for (;;) {
            const { value, done } = await reader.read()
            if (done) break
            const [got, left] = splitLines<LogLine>(rest + value)
            rest = left
            if (got.length) setLines((shown = [...shown, ...got.map((l) => l.msg.replace(ansi, ''))].slice(-5000)))
          }
        }
      } catch (e) {
        if (!ctl.signal.aborted) setFailed((e instanceof ApiError && e.detail) || 'Unable to read the log. Check your connection and try again.')
      }
    })()
    return () => ctl.abort()
  }, [path, live, attempt, running])
  const view = useMemo(() => logView(lines ?? [], q), [lines, q])
  useLayoutEffect(() => {
    if (atEnd.current && box.current) box.current.scrollTop = box.current.scrollHeight
  }, [view])
  return (
    <section aria-label="Log" className="jobs__log" data-tour="job-log">
      <div className="jobs__log-head">
        <h4>Log</h4>
        {(lines || live) && !failed && <p aria-live={q.trim() ? 'polite' : 'off'}>{view.words}</p>}
      </div>
      {failed ? (
        <p className="notice" role="status">
          {failed}{' '}
          <Button variant="ghost" onClick={() => setAttempt(attempt + 1)}>
            Try again
          </Button>
        </p>
      ) : !lines && !live ? (
        <Skeleton label="Reading the log" lines={4} />
      ) : (
        <>
          <div className="filters">
            <TextField label="Search the log" type="search" value={q} onChange={(e) => setQ(e.target.value)} autoComplete="off" spellCheck={false} maxLength={200} />
            <div className="page__actions">
              <Button aria-pressed={wrap} onClick={() => setWrap(!wrap)}>
                Wrap lines
              </Button>
              {!live && downloads === 'on' && (
                <ButtonLink href={`${path}?download=true`} download>
                  Download log
                </ButtonLink>
              )}
            </div>
          </div>
          <div
            ref={box}
            className={`live-logs__box${wrap ? ' live-logs__box--wrap' : ''}`}
            role="log"
            aria-label="Lines of the log"
            aria-live="off"
            tabIndex={0}
            onScroll={(e) => {
              const b = e.currentTarget
              atEnd.current = b.scrollTop + b.clientHeight >= b.scrollHeight - 8
            }}
          >
            {view.shown.length === 0 ? (
              <p className="live-logs__empty">{live && !lines ? 'Waiting for lines…' : 'Nothing to show.'}</p>
            ) : (
              <ol className="live-logs__lines">
                {view.shown.map((l, i) => (
                  <li key={i} className="live-logs__line">
                    <span className="live-logs__msg">{q.trim() ? highlight(l, q).map((p, n) => (p.match ? <mark key={n}>{p.text}</mark> : p.text)) : l || ' '}</span>
                  </li>
                ))}
              </ol>
            )}
          </div>
          {!live && downloads && downloads !== 'on' && <p className="igloo-page__muted">This igloo’s download rules let you read the log here, not save it.</p>}
        </>
      )}
    </section>
  )
}

/** My jobs (spec §23.4): every job in the person's igloos, soonest first. */
export function MyJobs() {
  const me = useOutletContext<Me | undefined>()
  const { data, error, reload } = useWatched<{ jobs: Job[] }>('/api/jobs', (d) => watchJobs(d.jobs))
  const act = useJobActions(reload)
  const [q, setQ] = useState('')
  const jobs = data?.jobs ?? []
  const found = jobs.filter((j) => `${j.name} ${j.igloo_name}`.toLowerCase().includes(q.trim().toLowerCase()))
  return (
    <main className="page" data-tour="my-jobs">
      <h1>My jobs</h1>
      <p className="page__hint">Commands and notebooks your igloos run without your browser open. Add one from an igloo’s Jobs tab.</p>
      {act.problem && (
        <p className="notice notice--error" role="alert">
          {act.problem}
        </p>
      )}
      {!data ? (
        error ? (
          <ErrorState title="Unable to load your jobs" onRetry={reload}>
            Check your connection and try again.
          </ErrorState>
        ) : (
          <Skeleton label="Loading your jobs" lines={6} />
        )
      ) : jobs.length === 0 ? (
        me?.jobs === false ? (
          <EmptyState title="Jobs aren’t part of your access">Your policies don’t let you run jobs. Ask your admin if you need one.</EmptyState>
        ) : (
          <EmptyState
            title="No jobs yet"
            action={
              <Link to="/" className="btn btn--primary">
                Choose an igloo
              </Link>
            }
          >
            Open one of your igloos and add a job on its Jobs tab.
          </EmptyState>
        )
      ) : (
        <>
          {jobs.length > 5 && (
            <div className="filters">
              <TextField label="Find a job" type="search" value={q} onChange={(e) => setQ(e.target.value)} autoComplete="off" spellCheck={false} />
            </div>
          )}
          {found.length === 0 ? (
            <EmptyState title={`No job matches “${q.trim()}”`} action={<Button onClick={() => setQ('')}>Show all jobs</Button>}>
              Search by the job’s name or its igloo’s.
            </EmptyState>
          ) : (
            <ul className="rows" aria-label="Your jobs, soonest first">
              {found.map((j) => (
                <JobRow key={j.id} job={j} to={`/igloos/${j.igloo_id}?tab=jobs&job=${j.id}`} act={act} canRun={me?.jobs !== false} igloo={<Link to={`/igloos/${j.igloo_id}`}>{j.igloo_name}</Link>} />
              ))}
            </ul>
          )}
        </>
      )}
      {act.dialogs}
    </main>
  )
}
