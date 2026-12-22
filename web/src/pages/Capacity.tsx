import { useState } from 'react'
import { ApiError, getJSON, sendJSON } from '../api/client'
import { Button, EmptyState, ErrorState, LineChart, Select, Skeleton, StatusBadge } from '../components'
import {
  committedText,
  forecastText,
  gb,
  priorityLabel,
  requestText,
  runningText,
  usedText,
  type CapacityGauge,
  type CapacityQueueItem,
  type CapacityReport,
} from './capacityView'
import { idleText, nearlyFull } from './quotaView'
import { StepUp } from './StepUp'
import { useLoad } from './useLoad'
import { timeZone } from '../time'

type Range = CapacityReport['range']
const ranges: { value: Range; label: string }[] = [
  { value: '24h', label: 'Last 24 hours' },
  { value: '7d', label: 'Last 7 days' },
  { value: '30d', label: 'Last 30 days' },
]

/** Admin → Capacity: what the cluster has committed and uses, its trend and forecast, the admission queue, and who holds the most (spec §12.9). */
export function Capacity() {
  const [range, setRange] = useState<Range>('24h')
  return <CapacityView key={range} range={range} onRange={setRange} />
}

function CapacityView({ range, onRange }: { range: Range; onRange: (r: Range) => void }) {
  const [notice, setNotice] = useState('')
  const loaded = useLoad<CapacityReport>(() => getJSON<CapacityReport>(`/api/admin/capacity?range=${range}`))
  if (loaded.status !== 'ready') {
    return (
      <main className="page">
        <h1>Capacity</h1>
        {loaded.status === 'loading' ? (
          <Skeleton label="Loading capacity" lines={8} />
        ) : loaded.error.status === 403 ? (
          <ErrorState title="You don’t have access to capacity">{loaded.error.detail || 'Reading it needs ops.live.view.'}</ErrorState>
        ) : (
          <ErrorState title="Unable to load capacity" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        )}
      </main>
    )
  }
  const report = loaded.data
  return (
    <main className="page">
      <h1>Capacity</h1>
      <p className="page__hint">
        A new or starting igloo waits in the queue when the cluster has committed its limit: {report.limits.cpu_overcommit}× its cores,{' '}
        {report.limits.mem_overcommit}× its memory and {report.limits.disk_ceiling_pct}% of its disk. Change these in Settings → Capacity &amp; queue.
        {report.sampled_at ? ` Last read ${clock(new Date(report.sampled_at))}.` : ' The cluster has not been read yet.'}
      </p>
      {notice && (
        <p className="notice" role="status">
          {notice}
        </p>
      )}
      {report.forecasts.map((f) => (
        <p key={f.resource} className="notice" role="status" data-tour="capacity-forecast">
          {forecastText(f)}
        </p>
      ))}
      <Gauges report={report} />
      <History report={report} range={range} onRange={onRange} />
      <Queue queue={report.queue} onChanged={(said) => (setNotice(said), loaded.retry())} />
      <Consumers report={report} />
      <Idle report={report} />
    </main>
  )
}

const clock = (t: Date) => t.toLocaleTimeString('en-GB', { timeZone: timeZone(), hour: '2-digit', minute: '2-digit' })
const day = (t: Date) => t.toLocaleString('en-GB', { timeZone: timeZone(), day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' })
const gbText = (mb: number) => `${Number(gb(mb).toFixed(1)).toLocaleString('en-GB')} GB`

function Gauges({ report }: { report: CapacityReport }) {
  const rows: { label: string; gauge: CapacityGauge; unit: string; scale?: number }[] = [
    { label: 'Cores', gauge: report.cores, unit: 'cores' },
    { label: 'Memory', gauge: report.memory_mb, unit: 'GB', scale: 1024 },
    { label: 'Disk', gauge: report.disk_gb, unit: 'GB' },
  ]
  return (
    <section aria-labelledby="capacity-now">
      <h2 id="capacity-now">Committed now</h2>
      <ul className="quota-bars" data-tour="capacity-gauges">
        {rows.map(({ label, gauge, unit, scale }) => {
          const high = gauge.limit > 0 && nearlyFull(gauge.committed, gauge.limit)
          const said = committedText(gauge, unit, scale)
          return (
            <li key={label}>
              <span className="quota-bars__label">{label}</span>
              <span className="quota-bars__value">
                {said}
                {high && (
                  <>
                    {' '}
                    <StatusBadge tone="danger">Nearly full</StatusBadge>
                  </>
                )}
                <span className="page__hint"> · {usedText(gauge, unit, scale)}</span>
              </span>
              {gauge.limit > 0 && (
                <span className="quota-bars__bar" role="meter" aria-label={label} aria-valuemin={0} aria-valuemax={gauge.limit} aria-valuenow={Math.min(gauge.committed, gauge.limit)} aria-valuetext={said}>
                  <span
                    className={high ? 'quota-bars__fill quota-bars__fill--high' : 'quota-bars__fill'}
                    style={{ width: `${Math.min(1, gauge.committed / gauge.limit) * 100}%` }}
                  />
                </span>
              )}
            </li>
          )
        })}
        <li>
          <span className="quota-bars__label">Igloos</span>
          <span className="quota-bars__value">{runningText(report.running, report.max_running)}</span>
        </li>
      </ul>
    </section>
  )
}

function History({ report, range, onRange }: { report: CapacityReport; range: Range; onRange: (r: Range) => void }) {
  const h = report.history
  const times = h.map((p) => p.at)
  return (
    <section aria-labelledby="capacity-history" data-tour="capacity-history">
      <div className="page__section-header">
        <h2 id="capacity-history">Trend</h2>
        <Select label="Range" value={range} onChange={(e) => onRange(e.target.value as Range)} data-tour="capacity-range">
          {ranges.map((r) => (
            <option key={r.value} value={r.value}>
              {r.label}
            </option>
          ))}
        </Select>
      </div>
      {h.length === 0 ? (
        <EmptyState title="Nothing recorded yet">Iglu reads the cluster every minute; the first readings appear soon.</EmptyState>
      ) : (
        <div className="quota-charts">
          <LineChart
            title="Cores"
            times={times}
            series={[
              { name: 'Committed', values: h.map((p) => p.cores_committed) },
              { name: 'In use', values: h.map((p) => p.cores_used) },
            ]}
            max={report.cores.limit}
            format={(n) => `${Number(n.toFixed(1))} cores`}
            formatTime={day}
          />
          <LineChart
            title="Memory"
            times={times}
            series={[
              { name: 'Committed', values: h.map((p) => p.memory_committed_mb) },
              { name: 'In use', values: h.map((p) => p.memory_used_mb) },
            ]}
            max={report.memory_mb.limit}
            format={gbText}
            formatTime={day}
          />
          <LineChart
            title="Disk"
            times={times}
            series={[
              { name: 'Committed', values: h.map((p) => p.disk_committed_gb) },
              { name: 'In use', values: h.map((p) => p.disk_used_gb) },
            ]}
            max={report.disk_gb.limit}
            format={(n) => `${Math.round(n).toLocaleString('en-GB')} GB`}
            formatTime={day}
          />
          <LineChart
            title="Running igloos"
            times={times}
            series={[{ name: 'Running', values: h.map((p) => p.running_igloos) }]}
            max={report.max_running}
            format={(n) => `${Math.round(n)} running`}
            formatTime={day}
          />
        </div>
      )}
    </section>
  )
}

function Queue({ queue, onChanged }: { queue: CapacityQueueItem[]; onChanged: (said: string) => void }) {
  const [busy, setBusy] = useState('')
  const [error, setError] = useState('')
  const [askSignIn, setAskSignIn] = useState(false)
  const act = (q: CapacityQueueItem, what: 'promote' | 'cancel') => {
    setBusy(`${q.igloo.id}:${what}`)
    setError('')
    sendJSON('POST', `/api/admin/capacity/queue/${q.igloo.id}/${what}`).then(
      () => {
        setBusy('')
        onChanged(what === 'promote' ? `${q.igloo.name} moved to the front of the queue.` : `${q.igloo.name} was taken out of the queue. ${q.owner.name} has been told.`)
      },
      (e: unknown) => {
        setBusy('')
        const failure = e instanceof ApiError ? e : new ApiError(0)
        if (failure.code === 'step_up_required') setAskSignIn(true)
        else setError(failure.detail || 'That did not work. Check your connection and try again.')
      },
    )
  }
  return (
    <section aria-labelledby="capacity-queue" data-tour="capacity-queue">
      <h2 id="capacity-queue">Queue</h2>
      {error && (
        <p className="notice notice--error" role="alert">
          {error}
        </p>
      )}
      {queue.length === 0 ? (
        <EmptyState title="Nothing is waiting">Igloos that wait for capacity or a team quota appear here, first in line at the top.</EmptyState>
      ) : (
        <ol className="rows" aria-label="Waiting igloos">
          {queue.map((q) => (
            <li key={q.igloo.id} className="rows__split">
              <div className="rows__grow">
                <div className="rows__title">
                  <span>
                    {q.position}. {q.igloo.name}
                  </span>
                  {priorityLabel(q.priority) && <StatusBadge tone="info">{priorityLabel(q.priority)}</StatusBadge>}
                </div>
                <div className="rows__meta">
                  <span>{q.owner.name}</span>
                  <span>{requestText(q)}</span>
                  <span>
                    Waiting since {clock(new Date(q.since))}, gives up at {clock(new Date(q.until))}
                  </span>
                </div>
                <div className="rows__meta">
                  <span>{q.reason}</span>
                </div>
              </div>
              {q.can_manage && (
                <div className="page__actions">
                  {q.priority !== 'promoted' && (
                    <Button variant="ghost" loading={busy === `${q.igloo.id}:promote`} onClick={() => act(q, 'promote')} data-tour="capacity-promote">
                      Move to front
                    </Button>
                  )}
                  <Button variant="ghost" loading={busy === `${q.igloo.id}:cancel`} onClick={() => act(q, 'cancel')} data-tour="capacity-cancel">
                    Take out
                  </Button>
                </div>
              )}
            </li>
          ))}
        </ol>
      )}
      <StepUp open={askSignIn} onClose={() => setAskSignIn(false)} />
    </section>
  )
}

function Consumers({ report }: { report: CapacityReport }) {
  const list = (title: string, id: string, rows: CapacityReport['top_people']) => (
    <div>
      <h3 id={id}>{title}</h3>
      {rows.length === 0 ? (
        <p className="page__hint">No running igloos.</p>
      ) : (
        <ol className="rows" aria-labelledby={id}>
          {rows.map((c) => (
            <li key={c.id}>
              <div className="rows__title">{c.name}</div>
              <div className="rows__meta">
                <span>
                  {c.cores} {c.cores === 1 ? 'core' : 'cores'} · {gbText(c.memory_mb)}
                </span>
                <span>
                  {c.igloos} {c.igloos === 1 ? 'igloo' : 'igloos'}
                </span>
              </div>
            </li>
          ))}
        </ol>
      )}
    </div>
  )
  return (
    <section aria-labelledby="capacity-top" data-tour="capacity-top">
      <h2 id="capacity-top">Biggest users now</h2>
      <div className="quota-charts">
        {list('People', 'capacity-top-people', report.top_people)}
        {report.top_groups.length > 0 && list('Groups', 'capacity-top-groups', report.top_groups)}
      </div>
    </section>
  )
}

function Idle({ report }: { report: CapacityReport }) {
  return (
    <section aria-labelledby="capacity-idle" data-tour="capacity-idle">
      <h2 id="capacity-idle">Idle for over an hour</h2>
      {report.idle.length === 0 ? (
        <EmptyState title="Nothing idle">Running igloos nobody has used for an hour appear here, so you can ask their owners to stop them.</EmptyState>
      ) : (
        <ul className="rows" aria-label="Idle igloos">
          {report.idle.map((i) => (
            <li key={i.igloo.id}>
              <div className="rows__title">
                <span>{i.igloo.name}</span>
                <StatusBadge tone="neutral">{idleText(i.idle_minutes)}</StatusBadge>
              </div>
              <div className="rows__meta">
                <span>{i.owner.name}</span>
                <span>
                  {i.cores} {i.cores === 1 ? 'core' : 'cores'} · {gbText(i.memory_mb)}
                </span>
              </div>
            </li>
          ))}
        </ul>
      )}
    </section>
  )
}
