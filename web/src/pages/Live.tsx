import { useMemo, useRef, useState, type ReactNode } from 'react'
import { Link } from 'react-router'
import { Button, Card, Checkbox, EmptyState, ErrorState, Select, Skeleton, StatusBadge, TextField } from '../components'
import { bytesText, percentText } from './iglooPageView'
import { statusTone, type IglooStatus } from './iglooView'
import './live.css'
import {
  choices,
  cpuText,
  diskText,
  durationText,
  eventText,
  filterIgloos,
  liveStatus,
  memoryText,
  netText,
  noFilters,
  owners,
  sortIgloos,
  sparkline,
  windowed,
  workerStateText,
  type Filters,
  type Header,
  type LiveIgloo,
  type SortKey,
  type Snapshot,
} from './liveView'
import './shell.css'
import { useLive, type Transport } from './useLive'

const rowHeight = 44
const timeOnly = new Intl.DateTimeFormat(undefined, { timeStyle: 'medium' })
const transportText: Record<Transport, string> = { websocket: 'Live', stream: 'Live (event stream)', polling: 'Refreshing every 5 seconds' }

/** Admin → Live: every igloo as it runs, the hosts and the platform's health (spec §19.5). */
export function Live() {
  const [attempt, setAttempt] = useState(0)
  const live = useLive(attempt)
  const [filters, setFilters] = useState<Filters>(noFilters)
  const [sort, setSort] = useState<{ key: SortKey; descending: boolean }>({ key: 'name', descending: false })

  return (
    <main className="page live-page">
      <div className="page__section-header">
        <h1>Live</h1>
        {live.snap && (
          <p className="live__connection" data-tour="live-connection">
            <span className={`live__dot${live.stale ? ' live__dot--stale' : ''}`} aria-hidden="true" />
            {live.stale ? 'Paused' : transportText[live.transport]} · sampled {timeOnly.format(new Date(live.snap.sampledAt))}
          </p>
        )}
      </div>
      <p className="page__hint">Every igloo as it runs, sampled from Proxmox every few seconds while this page is open.</p>
      {live.error ? (
        live.error.status === 403 ? (
          <ErrorState title="You don’t have access to the live console">{live.error.detail || 'Watching it needs the ops.live.view permission.'}</ErrorState>
        ) : (
          <ErrorState title="Unable to open the live console" onRetry={() => setAttempt((n) => n + 1)}>
            {live.error.detail || 'Check your connection and try again.'}
          </ErrorState>
        )
      ) : !live.snap ? (
        <Skeleton label="Opening the live console" lines={8} />
      ) : (
        <>
          {live.stale && (
            <p className="notice notice--error" role="alert">
              {live.stale} The figures below are from {timeOnly.format(new Date(live.snap.sampledAt))}.
            </p>
          )}
          <HeaderStrip header={live.snap.header} />
          <div className="live__body">
            <section aria-labelledby="live-igloos" className="live__igloos">
              <h2 id="live-igloos">Igloos</h2>
              <IglooFilters snap={live.snap} filters={filters} onChange={setFilters} />
              <IglooTable snap={live.snap} filters={filters} sort={sort} onSort={setSort} onClear={() => setFilters(noFilters)} />
            </section>
            <EventsFeed events={live.events} />
          </div>
        </>
      )}
    </main>
  )
}

function HeaderStrip({ header }: { header: Header }) {
  const nodes = header.nodes ?? []
  const workers = header.workers ?? []
  return (
    <section aria-label="Platform" className="live__strip" data-tour="live-header">
      {nodes.map((n) => (
        <Card key={n.name} className="live__gauge" title={n.name} aside={<StatusBadge tone={n.status === 'online' ? 'info' : 'danger'}>{n.status === 'online' ? 'Online' : n.status}</StatusBadge>}>
          <dl className="live__facts">
            <Gauge label="CPU" share={n.cpu} text={`${percentText(n.cpu)} of ${n.cores} cores`} />
            <Gauge label="Memory" share={n.memoryMax ? n.memory / n.memoryMax : 0} text={`${bytesText(n.memory)} of ${bytesText(n.memoryMax)}`} />
            <Gauge label="Disk" share={n.diskMax ? n.disk / n.diskMax : 0} text={`${bytesText(n.disk)} of ${bytesText(n.diskMax)}`} />
            <dt>Running</dt>
            <dd>{n.running === 1 ? '1 igloo' : `${n.running} igloos`}</dd>
          </dl>
        </Card>
      ))}
      <Card className="live__gauge" title="Platform">
        <dl className="live__facts">
          <dt>Queue</dt>
          <dd>{header.queue === 1 ? '1 igloo waiting' : `${header.queue} igloos waiting`}</dd>
          <dt>Egress refused</dt>
          <dd>{Math.round(header.egressDeniesPerMinute)} a minute</dd>
          <dt>Sign-ins</dt>
          <dd>{header.loginsLastHour} in the last hour</dd>
        </dl>
        <ul className="live__workers" aria-label="Background workers" data-tour="live-workers">
          {workers.map((w) => (
            <li key={w.name} className={`live__worker live__worker--${w.state}`} title={`${w.name}: ${workerStateText[w.state]}`}>
              <span aria-hidden="true" />
              {w.name}
              <span className="visually-hidden">: {workerStateText[w.state]}</span>
            </li>
          ))}
        </ul>
      </Card>
    </section>
  )
}

function Gauge({ label, share, text }: { label: string; share: number; text: string }) {
  return (
    <>
      <dt>{label}</dt>
      <dd>
        <span className="live__bar" aria-hidden="true">
          <span style={{ inlineSize: `${Math.min(100, Math.round(share * 100))}%` }} className={share > 0.85 ? 'live__bar--high' : undefined} />
        </span>
        {text}
      </dd>
    </>
  )
}

function IglooFilters({ snap, filters, onChange }: { snap: Snapshot; filters: Filters; onChange: (f: Filters) => void }) {
  const set = <K extends keyof Filters>(key: K, value: Filters[K]) => onChange({ ...filters, [key]: value })
  return (
    <div className="filters live__filters" role="search" data-tour="live-filters">
      <TextField label="Search" type="search" placeholder="Name, owner, address, template" value={filters.q} onChange={(e) => set('q', e.target.value)} autoComplete="off" spellCheck={false} maxLength={100} />
      <Select label="Status" value={filters.status} onChange={(e) => set('status', e.target.value)}>
        <option value="">Any</option>
        {choices(snap.igloos, (ig) => ig.status).map((s) => (
          <option key={s} value={s}>
            {liveStatus(s)}
          </option>
        ))}
      </Select>
      <Select label="Owner" value={filters.owner} onChange={(e) => set('owner', e.target.value)}>
        <option value="">Anyone</option>
        {owners(snap.igloos).map((o) => (
          <option key={o.id} value={o.id}>
            {o.name}
          </option>
        ))}
      </Select>
      <Select label="Template" value={filters.template} onChange={(e) => set('template', e.target.value)}>
        <option value="">Any</option>
        {choices(snap.igloos, (ig) => ig.template).map((t) => (
          <option key={t}>{t}</option>
        ))}
      </Select>
      <Select label="Node" value={filters.node} onChange={(e) => set('node', e.target.value)}>
        <option value="">Any</option>
        {choices(snap.igloos, (ig) => ig.node).map((n) => (
          <option key={n}>{n}</option>
        ))}
      </Select>
      <Checkbox label="CPU over 80%" checked={filters.hot} onChange={(e) => set('hot', e.target.checked)} />
      <Checkbox label="Idle over 2 hours" checked={filters.idle} onChange={(e) => set('idle', e.target.checked)} />
    </div>
  )
}

const columns: { key: SortKey; label: string; numeric?: boolean }[] = [
  { key: 'status', label: 'Status' },
  { key: 'name', label: 'Name' },
  { key: 'owner', label: 'Owner' },
  { key: 'kind', label: 'Kind' },
  { key: 'template', label: 'Template' },
  { key: 'node', label: 'Node' },
  { key: 'uptime', label: 'Up for', numeric: true },
  { key: 'idle', label: 'Idle for', numeric: true },
  { key: 'cpu', label: 'CPU', numeric: true },
  { key: 'memory', label: 'Memory', numeric: true },
  { key: 'netIn', label: 'Net in', numeric: true },
  { key: 'netOut', label: 'Net out', numeric: true },
  { key: 'disk', label: 'Disk', numeric: true },
]

function IglooTable(props: { snap: Snapshot; filters: Filters; sort: { key: SortKey; descending: boolean }; onSort: (s: { key: SortKey; descending: boolean }) => void; onClear: () => void }) {
  const { snap, filters, sort, onSort, onClear } = props
  const rows = useMemo(() => sortIgloos(filterIgloos(snap.igloos, filters), sort.key, sort.descending), [snap.igloos, filters, sort])
  const scroller = useRef<HTMLDivElement>(null)
  const [scroll, setScroll] = useState({ top: 0, height: 480 })
  const { first, last } = windowed(rows.length, scroll.top, scroll.height, rowHeight)

  if (snap.igloos.length === 0) return <EmptyState title="No igloos yet">Igloos appear here as soon as someone makes one.</EmptyState>
  if (rows.length === 0)
    return (
      <EmptyState title="No igloos match" action={<Button onClick={onClear}>Clear filters</Button>}>
        Try another search or fewer filters.
      </EmptyState>
    )
  return (
    <div
      ref={scroller}
      className="live__scroller"
      tabIndex={0}
      role="region"
      aria-label="Igloos, scroll for more"
      onScroll={(e) => setScroll({ top: e.currentTarget.scrollTop, height: e.currentTarget.clientHeight })}
      data-tour="live-igloos"
    >
      <div role="table" aria-label="Igloos" aria-rowcount={rows.length + 1} className="live__table">
        <div role="rowgroup" className="live__head">
          <div role="row" aria-rowindex={1} className="live__row">
            {columns.map((c) => (
              <div role="columnheader" key={c.key} aria-sort={sort.key === c.key ? (sort.descending ? 'descending' : 'ascending') : 'none'} className={c.numeric ? 'live__num' : undefined}>
                <button type="button" onClick={() => onSort({ key: c.key, descending: sort.key === c.key ? !sort.descending : !!c.numeric })}>
                  {c.label}
                  <span aria-hidden="true">{sort.key === c.key ? (sort.descending ? ' ↓' : ' ↑') : ''}</span>
                </button>
              </div>
            ))}
          </div>
        </div>
        <div role="rowgroup" style={{ blockSize: rows.length * rowHeight, position: 'relative' }}>
          {rows.slice(first, last).map((ig, i) => (
            <IglooRow key={ig.id} igloo={ig} history={snap.history[ig.id]} index={first + i} />
          ))}
        </div>
      </div>
    </div>
  )
}

function IglooRow({ igloo: ig, history, index }: { igloo: LiveIgloo; history?: Snapshot['history'][string]; index: number }) {
  const cell = (children: ReactNode, numeric = false) => <div role="cell" className={numeric ? 'live__num' : undefined}>{children}</div>
  return (
    <div role="row" aria-rowindex={index + 2} className="live__row" style={{ position: 'absolute', insetBlockStart: index * rowHeight, blockSize: rowHeight }}>
      {cell(<StatusBadge tone={statusTone(ig.status as IglooStatus) ?? 'neutral'}>{liveStatus(ig.status)}</StatusBadge>)}
      {cell(
        <span className="live__name">
          <Link to={`/igloos/${ig.id}`}>{ig.name}</Link>
          {ig.quarantined && <StatusBadge tone="danger">Quarantined</StatusBadge>}
          {ig.legalHold && <StatusBadge tone="neutral">Legal hold</StatusBadge>}
        </span>,
      )}
      {cell(ig.owner)}
      {cell(ig.kind === 'lxc' ? 'Container' : ig.kind || '–')}
      {cell(ig.template ? `${ig.template} ${ig.version}` : '–')}
      {cell(
        <>
          {ig.node || '–'}
          {ig.ip && <span className="live__muted"> {ig.ip}</span>}
        </>,
      )}
      {cell(ig.status === 'running' ? durationText(ig.uptime) : '–', true)}
      {cell(ig.status === 'running' && ig.idle ? durationText(ig.idle) : '–', true)}
      {cell(
        <>
          <Spark values={history?.cpu} max={1} label={`CPU over the last ten minutes`} />
          {cpuText(ig)}
        </>,
        true,
      )}
      {cell(
        <>
          <Spark values={history?.memory} max={ig.memoryMax ?? 0} label="Memory over the last ten minutes" />
          {memoryText(ig)}
        </>,
        true,
      )}
      {cell(netText(ig.netIn), true)}
      {cell(netText(ig.netOut), true)}
      {cell(diskText(ig), true)}
    </div>
  )
}

function Spark({ values, max, label }: { values?: number[] | null; max: number; label: string }) {
  const points = sparkline(values, max, 60, 16)
  if (!points) return null
  return (
    <svg className="live__spark" viewBox="0 0 60 16" width="60" height="16" role="img" aria-label={label}>
      <polyline points={points} fill="none" />
    </svg>
  )
}

function EventsFeed({ events }: { events: { at: string; igloo: string; name: string; kind: string; from?: string; to?: string }[] }) {
  return (
    <aside className="live__events" aria-labelledby="live-events" data-tour="live-events">
      <h2 id="live-events">Events</h2>
      {events.length === 0 ? (
        <p className="live__muted">Lifecycle changes appear here as they happen while the page is open.</p>
      ) : (
        <ol className="rows" aria-label="Events" aria-live="polite">
          {events.map((e) => (
            <li key={`${e.at}-${e.igloo}-${e.to}`}>
              <div className="rows__title">
                <Link to={`/igloos/${e.igloo}`}>{eventText(e)}</Link>
              </div>
              <div className="rows__meta">
                <time dateTime={e.at}>{timeOnly.format(new Date(e.at))}</time>
              </div>
            </li>
          ))}
        </ol>
      )}
    </aside>
  )
}
