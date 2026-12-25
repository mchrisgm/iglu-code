import { useEffect, useState } from 'react'
import { Link, Navigate, useOutletContext, useParams, useSearchParams } from 'react-router'
import { getJSON, tagSource, type ApiError, type Me } from '../api/client'
import type { components } from '../api/schema'
import { Button, ButtonLink, Card, EmptyState, ErrorState, LineChart, Skeleton, StatusBadge, Time } from '../components'
import { IglooData } from './IglooData'
import { CloneRepo } from './CloneRepo'
import { bytesText, canClone, charts, cleanupHint, eventFailed, eventText, type DiskUsage, type Timeframe, type TimelineEvent } from './iglooPageView'
import { archiveText, badgeOf, busy, desktopRecordingText, editorPageAction, hostDown, kindName, lifetimeOver, practiceText, recordingText, sizeText, underReview, type Igloo } from './iglooView'
import { cpuText, diskText, durationText, memoryText, netText, statusNow, type LiveIgloo } from './liveView'
import { PRBadge, PRNotice } from './PullRequest'
import { ReportProblem } from './ReportProblem'
import { useLoad } from './useLoad'
import { useOwnLive } from './useOwnLive'
import { HostingTab } from './Hosting'
import { DownloadsTab } from './Downloads'
import { SetupPanel, useSetup } from './SetupPanel'
import { Sharing } from './Sharing'
import { Together } from './Together'
import { JobsTab, watchJobs, type IglooJobs } from './Jobs'
import { useWatched } from './useWatched'
import './igloo-page.css'
import { dateFormat, timeZone } from '../time'

type Graphs = components['schemas']['IglooGraphs']
type Timeline = components['schemas']['IglooTimeline']

/** Iglu reads Proxmox at most once a minute per igloo (spec §19.3), so the page asks no more often. */
const refreshEvery = 60_000

const clock = dateFormat({ timeStyle: 'short' }).format
const dayClock = dateFormat({ weekday: 'short', hour: 'numeric', minute: '2-digit' }).format
const when = dateFormat({ dateStyle: 'medium', timeStyle: 'short' }).format
const timeframes: { id: Timeframe; label: string }[] = [
  { id: 'hour', label: 'Hour' },
  { id: 'day', label: 'Day' },
  { id: 'week', label: 'Week' },
]

const back = (
  <Link to="/" className="page__back">
    Dashboard
  </Link>
)

const unavailable = (e: ApiError) => (e.code === 'statistics_unavailable' ? 'Iglu can’t reach the cluster’s statistics right now.' : 'Check your connection and try again.')

/** The igloo detail page's overview (spec §19.3): usage charts, disk usage by folder, and what happened to it. */
export function IglooPage() {
  const { id = '' } = useParams()
  const [params] = useSearchParams()
  // An editor's deep link (spec §12.20) to an action runs it from the igloo's card on the Dashboard,
  // unless it is one of the dialogs this page has.
  const action = params.get('action')
  if (action && !editorPageAction(params)) return <Navigate to={`/?${new URLSearchParams({ igloo: id, action, source: params.get('source') ?? '' })}`} replace />
  return <IglooDetails id={id} />
}

function IglooDetails({ id }: { id: string }) {
  const loaded = useLoad(() => getJSON<Igloo>(`/api/igloos/${id}`))
  if (loaded.status !== 'ready') {
    return (
      <main className="page">
        {back}
        {loaded.status === 'loading' ? (
          <Skeleton label="Loading the igloo" lines={8} />
        ) : loaded.error.status === 404 ? (
          <ErrorState title="No such igloo">It may have been deleted, or it isn’t yours.</ErrorState>
        ) : (
          <ErrorState title="Unable to load the igloo" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        )}
      </main>
    )
  }
  return <IglooOverview igloo={loaded.data} onChanged={loaded.refresh} />
}

function IglooOverview({ igloo, onChanged }: { igloo: Igloo; onChanged: () => void }) {
  const me = useOutletContext<Me | undefined>()
  const [params, setParams] = useSearchParams()
  const tab = params.get('tab')
  // A deep link opens its dialog once: the address is cleared so a reload does not, and what the
  // dialog sends is audited as coming from the editor until it closes.
  const [deep, setDeep] = useState(() => editorPageAction(params))
  useEffect(() => {
    if (deep) setParams(deep.action === 'request-access' || deep.action === 'report-problem' ? {} : { tab: deep.action === 'run-job' ? 'jobs' : 'hosting' }, { replace: true })
  }, [])
  useEffect(() => (deep?.editor ? tagSource('editor') : undefined), [deep])
  const done = () => setDeep(undefined)
  const live = useOwnLive(igloo.id)
  const status = statusNow(igloo, live) as Igloo['status']
  // Stopping, or an update that ended, changes what Iglu knows of its pull request.
  useEffect(() => {
    if (igloo.pr && status !== igloo.status) onChanged()
  }, [status])
  // An update can be over between two live figures, which then never show it.
  useEffect(() => {
    if (!igloo.pr || !busy(igloo.status)) return
    const timer = setTimeout(onChanged, 2000)
    return () => clearTimeout(timer)
  }, [igloo])
  const size = sizeText(igloo.settings)
  const over = lifetimeOver(igloo.created_at, igloo.settings, new Date())
  const jobs = useWatched<IglooJobs>(`/api/igloos/${igloo.id}/jobs`, (d) => watchJobs(d.jobs))
  // Off in the person's policies hides jobs (spec §23.2), but not those saved before. An admin who may only look gets 404.
  // Windows igloos have neither jobs nor hosting (D-926).
  const windows = igloo.workspace_kind === 'vm_windows'
  const noJobs = windows || jobs.error?.status === 404 || (jobs.data?.limits.jobs === 'off' && jobs.data.jobs.length === 0)
  // What the repository's own file set up (spec §11.1), and the sites and jobs it suggests.
  const setup = useSetup(igloo.id, !!igloo.setup)
  const badge = badgeOf({ ...igloo, status, setup: igloo.setup && { ...igloo.setup, state: setup.data?.state ?? igloo.setup.state } })
  return (
    <main className="page igloo-page" data-tour="igloo-page">
      {back}
      <div className="igloo-page__head">
        <h1>{igloo.name}</h1>
        <StatusBadge tone={badge.tone}>{badge.label}</StatusBadge>
        {igloo.pr && <PRBadge pr={igloo.pr} />}
        {igloo.practice && <StatusBadge tone="info">Practice</StatusBadge>}
        {igloo.workspace_kind !== 'lxc' && <StatusBadge tone="neutral">{kindName[igloo.workspace_kind]}</StatusBadge>}
        {igloo.crossing && (
          <span data-tour="igloo-crossing" title={`${igloo.crossing.barrier.name}: ${igloo.crossing.reason}`}>
            <StatusBadge tone="info">{`Wall crossing until ${new Date(igloo.crossing.expires_at ?? '').toLocaleDateString(undefined, { timeZone: timeZone() })}`}</StatusBadge>
          </span>
        )}
        <ButtonLink href={`/api/igloos/${igloo.id}/export-settings`} download variant="ghost" className="igloo-page__export" data-tour="igloo-export-settings">
          Export settings
        </ButtonLink>
        {canClone(status, me?.id === igloo.owner_id) && <CloneRepo igloo={igloo} />}
        {!me?.home && me?.id === igloo.owner_id && (
          <Button variant="ghost" onClick={() => setDeep({ action: 'report-problem', editor: false })} data-tour="igloo-report-problem">
            Report a problem
          </Button>
        )}
      </div>
      {deep?.action === 'report-problem' && <ReportProblem igloo={igloo.id} onClose={done} />}
      <p className="igloo-page__facts">
        {[igloo.description, `${igloo.template_id} ${igloo.template_version}`, size].filter(Boolean).join(' · ')}
      </p>
      {igloo.practice && (
        <p className="notice" data-tour="igloo-practice">
          {practiceText(igloo.practice.deletes_at, new Date())}
        </p>
      )}
      <PRNotice igloo={igloo} status={status} owner={me?.id === igloo.owner_id} onChanged={onChanged} />
      {igloo.archive && status === 'archived' && (
        <p className="notice" data-tour="igloo-archive">
          {archiveText(igloo.archive, over)} {me?.id === igloo.owner_id && !over && <Link to="/">Resume it on the Dashboard</Link>}
        </p>
      )}
      {igloo.host_unavailable && (
        <p className="notice notice--error" data-tour="igloo-host-unavailable">
          {hostDown}
        </p>
      )}
      {status === 'quarantined' && (
        <p className="notice notice--error" data-tour="igloo-under-review">
          {underReview}
        </p>
      )}
      {(igloo.commands_kept_days ?? igloo.recordings_kept_days) !== undefined && (
        <p className="notice" data-tour="igloo-recorded">
          {igloo.recordings_kept_days === undefined ? recordingText(igloo.commands_kept_days!) : desktopRecordingText(igloo.recordings_kept_days)} {me?.id === igloo.owner_id && <Link to="/my-data">See what Iglu records about you</Link>}
        </p>
      )}
      <nav className="tabs" aria-label="Views of this igloo" data-tour="igloo-tabs">
        <Link to={`/igloos/${igloo.id}`} aria-current={tab === 'hosting' || tab === 'jobs' || tab === 'downloads' ? undefined : 'page'}>
          Overview
        </Link>
        {!windows && (
          <Link to={`/igloos/${igloo.id}?tab=hosting`} aria-current={tab === 'hosting' ? 'page' : undefined} data-tour="igloo-hosting-tab">
            Hosting
          </Link>
        )}
        {!noJobs && (
          <Link to={`/igloos/${igloo.id}?tab=jobs`} aria-current={tab === 'jobs' ? 'page' : undefined} data-tour="igloo-jobs-tab">
            Jobs
          </Link>
        )}
        <Link to={`/igloos/${igloo.id}?tab=downloads`} aria-current={tab === 'downloads' ? 'page' : undefined} data-tour="igloo-downloads-tab">
          Downloads
        </Link>
      </nav>
      {tab === 'hosting' ? (
        <HostingTab iglooId={igloo.id} running={status === 'running'} setup={setup.data} open={deep?.action === 'host-port' || deep?.action === 'rename-site' ? deep : undefined} onOpened={done} />
      ) : tab === 'jobs' ? (
        <JobsTab iglooId={igloo.id} setup={setup.data} owner={me?.id === igloo.owner_id} running={status === 'running'} downloads={String(igloo.settings['features.file_download'] ?? 'approval')} loaded={jobs} open={deep?.action === 'run-job' ? deep.job : undefined} onOpened={done} />
      ) : tab === 'downloads' ? (
        <DownloadsTab iglooId={igloo.id} running={status === 'running'} level={String(igloo.settings['features.file_download'] ?? 'approval')} />
      ) : (
        <>
          {status === 'running' && <Now igloo={live.igloo} off={live.off} />}
          {!me?.home && me?.id === igloo.owner_id && status !== 'quarantined' && <Together igloo={igloo.id} name={igloo.name} running={status === 'running'} windows={windows} />}
          {!!igloo.setup?.steps && <SetupPanel iglooId={igloo.id} owner={me?.id === igloo.owner_id} running={status === 'running'} setup={setup} />}
          <Usage id={igloo.id} />
          <IglooData id={igloo.id} kind={igloo.workspace_kind} owner={me?.id === igloo.owner_id} running={status === 'running'} ask={deep?.action === 'request-access' ? deep.data : undefined} onAsked={done} />
          <div className="igloo-page__columns">
            <Disk key={status} id={igloo.id} running={status === 'running'} />
            <Events id={igloo.id} changes={live.changes} />
            {!me?.home && me?.id === igloo.owner_id && status !== 'quarantined' && <Sharing igloo={igloo.id} name={igloo.name} />}
          </div>
        </>
      )}
    </main>
  )
}

/** The igloo's figures now, every 2 seconds over the owner's live view (spec §19.5). */
function Now({ igloo: ig, off }: { igloo?: LiveIgloo; off?: string }) {
  if (!ig) return off ? <p className="igloo-page__muted">{off}</p> : null
  const figures: [string, string][] = [
    ['Processor', cpuText(ig)],
    ['Memory', memoryText(ig)],
    ['Network', ig.netIn == null && ig.netOut == null ? '–' : `${netText(ig.netIn)} in, ${netText(ig.netOut)} out`],
    ['Disk', diskText(ig)],
    ['Running for', durationText(ig.uptime)],
  ]
  return (
    <section className="igloo-page__now" aria-labelledby="now-title" data-tour="igloo-now">
      <h2 id="now-title">Now</h2>
      <dl>
        {figures.map(([k, v]) => (
          <div key={k}>
            <dt>{k}</dt>
            <dd>{v}</dd>
          </div>
        ))}
      </dl>
      {off && <p className="igloo-page__muted">{off}</p>}
    </section>
  )
}

export function Usage({ id }: { id: string }) {
  const [timeframe, setTimeframe] = useState<Timeframe>('hour')
  return (
    <section className="igloo-page__usage" aria-labelledby="usage-title" data-tour="igloo-charts">
      <div className="igloo-page__section-head">
        <h2 id="usage-title">Usage</h2>
        <div className="segmented" role="group" aria-label="Time range" data-tour="igloo-timeframe">
          {timeframes.map((t) => (
            <button key={t.id} type="button" aria-pressed={timeframe === t.id} onClick={() => setTimeframe(t.id)}>
              {t.label}
            </button>
          ))}
        </div>
      </div>
      <UsageCharts key={timeframe} id={id} timeframe={timeframe} />
    </section>
  )
}

function UsageCharts({ id, timeframe }: { id: string; timeframe: Timeframe }) {
  const loaded = useLoad(() => getJSON<Graphs>(`/api/igloos/${id}/graphs?timeframe=${timeframe}`))
  const { retry } = loaded
  useEffect(() => {
    const timer = setInterval(retry, refreshEvery)
    return () => clearInterval(timer)
  }, [retry])
  // Keep the last charts on screen while a refresh loads, so they don't flicker every minute.
  const [shown, setShown] = useState<Graphs>()
  useEffect(() => {
    if (loaded.status === 'ready') setShown(loaded.data)
  }, [loaded])
  const data = loaded.status === 'ready' ? loaded.data : shown
  if (!data) {
    return loaded.status === 'error' ? (
      <ErrorState title="Can’t load the charts" onRetry={retry}>
        {unavailable(loaded.error)}
      </ErrorState>
    ) : (
      <Skeleton label="Loading the charts" lines={6} />
    )
  }
  if (data.points.length === 0) {
    if (data.storageOnly) return <EmptyState title="In the archive">This igloo uses no CPU, memory or network, and no disk but its archive.</EmptyState>
    return <EmptyState title="Nothing recorded yet">Charts appear once the igloo has been running for a minute or two.</EmptyState>
  }
  const times = data.points.map((p) => p.time)
  return (
    <>
      {data.storageOnly && <p className="notice">This igloo is saved, so it uses no CPU, memory or network. Only its storage is shown.</p>}
      <div className="igloo-page__charts">
        {charts(data.points, data.storageOnly).map((c) => (
          <Card key={c.title}>
            <LineChart title={c.title} times={times} series={c.series} max={c.max} format={c.format} formatTime={timeframe === 'week' ? dayClock : clock} />
          </Card>
        ))}
      </div>
    </>
  )
}

export function Disk({ id, running }: { id: string; running: boolean }) {
  const loaded = useLoad(() => (running ? getJSON<DiskUsage>(`/api/igloos/${id}/disk-usage`) : Promise.resolve(undefined)))
  let body
  if (!running) body = <EmptyState title="Not running">Disk usage by folder shows while the igloo is running.</EmptyState>
  else if (loaded.status === 'loading') body = <Skeleton label="Measuring the work folder" lines={5} />
  else if (loaded.status === 'error')
    body = (
      <ErrorState title="Can’t measure the work folder" onRetry={loaded.retry}>
        The igloo didn’t answer. Try again in a moment.
      </ErrorState>
    )
  else if (!loaded.data?.checked) body = <EmptyState title="Not measured">Disk usage by folder shows while the igloo is running.</EmptyState>
  else body = <Folders usage={loaded.data} />
  return (
    <Card title="Disk usage" className="igloo-page__disk" data-tour="igloo-disk-usage">
      {body}
    </Card>
  )
}

function Folders({ usage }: { usage: DiskUsage }) {
  const total = usage.folders.reduce((sum, f) => sum + f.bytes, usage.restBytes)
  const rows = [...usage.folders, ...(usage.restBytes > 0 ? [{ name: 'Everything else', bytes: usage.restBytes }] : [])]
  const hint = cleanupHint(usage)
  return (
    <>
      <p className="igloo-page__muted">
        {bytesText(total)} in <code>{usage.path}</code>
        {usage.measuredAt && `, measured at ${clock(new Date(usage.measuredAt))}`}.
        {!usage.complete && ' The folder is very large, so these are at least the sizes shown.'}
      </p>
      {rows.length === 0 ? (
        <p>The work folder is empty.</p>
      ) : (
        <ul className="folders" aria-label="Largest folders">
          {rows.map((f) => (
            <li key={f.name}>
              <span className="folders__name">{f.name}</span>
              <span className="folders__size">{bytesText(f.bytes)}</span>
              <span className="folders__bar" aria-hidden="true">
                <span style={{ width: `${total > 0 ? (f.bytes / total) * 100 : 0}%` }} />
              </span>
            </li>
          ))}
        </ul>
      )}
      {hint && (
        <p className="notice" data-tour="igloo-clean-up">
          <strong>Clean up: </strong>
          {hint}
        </p>
      )}
    </>
  )
}

export function Events({ id, changes = 0 }: { id: string; changes?: number }) {
  const [events, setEvents] = useState<TimelineEvent[]>()
  const [next, setNext] = useState<number>()
  const [failed, setFailed] = useState(false)
  const [loading, setLoading] = useState(false)
  const load = (before?: number) => {
    setLoading(true)
    setFailed(false)
    getJSON<Timeline>(`/api/igloos/${id}/timeline${before ? `?before=${before}` : ''}`).then(
      (t) => {
        setEvents((had) => [...(before ? (had ?? []) : []), ...t.events])
        setNext(t.nextBefore)
        setLoading(false)
      },
      () => {
        setFailed(true)
        setLoading(false)
      },
    )
  }
  // A live status change reads the newest events again, keeping the list on screen.
  useEffect(() => load(), [id, changes])
  return (
    <Card title="Events" className="igloo-page__events" data-tour="igloo-timeline">
      {!events ? (
        failed ? (
          <ErrorState title="Can’t load the events" onRetry={() => load()}>
            Check your connection and try again.
          </ErrorState>
        ) : (
          <Skeleton label="Loading the events" lines={5} />
        )
      ) : (
        <>
          <ol className="timeline" aria-label="Events, newest first">
            {events.map((e) => (
              <li key={e.id ?? 'created'} className={eventFailed(e) ? 'timeline__item timeline__item--failed' : 'timeline__item'}>
                <Time at={e.at} exact>{when(new Date(e.at))}</Time>
                <span>{eventText(e)}</span>
                {e.output && (
                  <details className="timeline__output" data-tour="igloo-event-output">
                    <summary>What the script printed</summary>
                    <pre tabIndex={0} aria-label="What the script printed">
                      {e.output}
                    </pre>
                  </details>
                )}
              </li>
            ))}
          </ol>
          {failed && (
            <p className="notice notice--error" role="alert">
              Unable to load older events. Check your connection and try again.
            </p>
          )}
          {next !== undefined && (
            <Button variant="ghost" loading={loading} onClick={() => load(next)}>
              Show older events
            </Button>
          )}
        </>
      )}
    </Card>
  )
}
