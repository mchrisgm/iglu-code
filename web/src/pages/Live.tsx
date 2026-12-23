import { useMemo, useRef, useState, type ReactNode } from 'react'
import { Link, useOutletContext } from 'react-router'
import type { Me } from '../api/client'
import { Button, Card, Checkbox, Dialog, EmptyState, ErrorState, Icon, Select, Skeleton, StatusBadge, TextField, Time } from '../components'
import { countsText } from './alertView'
import { exposureNames, stateOf } from './hostingView'
import { bytesText, percentText } from './iglooPageView'
import { statusTone, type IglooStatus } from './iglooView'
import './live.css'
import {
  alertBadge,
  choices,
  columns,
  cpuText,
  gpuCell,
  diskText,
  durationText,
  eventLink,
  eventText,
  filterIgloos,
  fixedColumns,
  flags,
  groups,
  haltText,
  kindText,
  liveStatus,
  memoryText,
  netText,
  nodeBadge,
  noFilters,
  owners,
  parseViews,
  primaryGroup,
  sessionText,
  sortIgloos,
  sparkline,
  toCSV,
  viewsKey,
  windowed,
  withView,
  workerStateText,
  type Column,
  type Filters,
  type Header,
  type LiveEvent,
  type LiveIgloo,
  type SortKey,
  type Snapshot,
  type View,
} from './liveView'
import './shell.css'
import { LiveDrawer } from './LiveDrawer'
import { LiveLogs } from './LiveLogs'
import { useLive, type Transport } from './useLive'
import { Nudge } from './Nudge'
import { dateFormat } from '../time'

const rowHeight = 44
const actionsWidth = '6rem'
const timeOnly = dateFormat({ timeStyle: 'medium' })
const transportText: Record<Transport, string> = { websocket: 'Live', stream: 'Live (event stream)', polling: 'Refreshing every 5 seconds' }

/** Admin → Live: every igloo as it runs, the hosts and the platform's health (spec §19.5). */
export function Live() {
  const [attempt, setAttempt] = useState(0)
  const live = useLive(attempt)
  const me = useOutletContext<Me>()
  const [filters, setFilters] = useState<Filters>(noFilters)
  const [sort, setSort] = useState<{ key: SortKey; descending: boolean }>({ key: 'name', descending: false })
  const [hidden, setHidden] = useState<SortKey[]>([])
  const [view, setView] = useState('')
  const [opened, setOpened] = useState<string>()
  const openedIgloo = live.snap?.igloos.find((ig) => ig.id === opened)
  const shown = columns.filter((c) => !hidden.includes(c.key))
  const rows = useMemo(() => (live.snap ? sortIgloos(filterIgloos(live.snap.igloos, filters), sort.key, sort.descending) : []), [live.snap, filters, sort])
  const apply = (v: View | undefined) => {
    setView(v?.name ?? '')
    setFilters(v?.filters ?? noFilters)
    setSort(v?.sort ?? { key: 'name', descending: false })
    setHidden(v?.hidden ?? [])
  }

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
      <Nudge feature="live" tutorial="live-console" />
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
              <ViewBar current={{ name: view, filters, sort, hidden }} rows={rows} shown={shown} onApply={apply} onHidden={setHidden} />
              <IglooTable snap={live.snap} rows={rows} shown={shown} sort={sort} onSort={setSort} onClear={() => setFilters(noFilters)} onOpen={setOpened} />
            </section>
            <EventsFeed events={live.events} />
          </div>
          <LiveLogs logs={live.logs} transport={live.transport} permissions={me.permissions} />
          {openedIgloo && <LiveDrawer key={openedIgloo.id} igloo={openedIgloo} permissions={me.permissions} logs={live.logs} transport={live.transport} onClose={() => setOpened(undefined)} />}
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
      {header.halts.length > 0 && (
        <ul className="live__halts" aria-label="Freezes and emergency stops" data-tour="live-halts">
          {header.halts.map((h, i) => (
            <li key={i} className={h.kind === 'freeze' ? 'banner banner--info' : 'banner'}>
              <Icon name="alert" /> {haltText(h)} <Link to="/admin/operations">Open Operations</Link>
            </li>
          ))}
        </ul>
      )}
      {nodes.map((n) => (
        <Card key={n.name} className="live__gauge" title={n.name} aside={<StatusBadge tone={nodeBadge(n).tone}>{nodeBadge(n).label}</StatusBadge>}>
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
          <dt>Running</dt>
          <dd>{header.runningCap ? `${header.running} of at most ${header.runningCap} igloos` : header.running === 1 ? '1 igloo' : `${header.running} igloos`}</dd>
          <dt>Queue</dt>
          <dd>{header.queue === 1 ? '1 igloo waiting' : `${header.queue} igloos waiting`}</dd>
          <dt>Browser sessions</dt>
          <dd>{header.browserSessions} open</dd>
          <dt>Tunnels</dt>
          <dd>{header.tunnels} open</dd>
          <dt>SSH connections</dt>
          <dd>{header.sshSessions} open</dd>
          <dt>Hosted sites</dt>
          <dd>{`${header.sitesUp} up, ${header.sitesDown} down`}</dd>
          {header.alerts && (
            <>
              <dt>Unresolved alerts</dt>
              <dd data-tour="live-alerts">
                <Link to="/admin/alerts">{countsText(header.alerts)}</Link>
              </dd>
            </>
          )}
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
      <Select label="Group" value={filters.group} onChange={(e) => set('group', e.target.value)}>
        <option value="">Any</option>
        {groups(snap.igloos).map((g) => (
          <option key={g.id} value={g.id}>
            {g.name}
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
      <Checkbox label="Has a firm-wide site" checked={filters.firm} onChange={(e) => set('firm', e.target.checked)} />
      {snap.header.alerts && <Checkbox label="Has alerts" checked={filters.alerts} onChange={(e) => set('alerts', e.target.checked)} />}
    </div>
  )
}

/** The current view's tools: saved views, the column chooser and CSV export (spec §19.5). */
function ViewBar({ current, rows, shown, onApply, onHidden }: { current: View; rows: LiveIgloo[]; shown: Column[]; onApply: (v: View | undefined) => void; onHidden: (h: SortKey[]) => void }) {
  const [views, setViews] = useState(() => parseViews(readViews()))
  const [saving, setSaving] = useState(false)
  const [choosing, setChoosing] = useState(false)
  const [name, setName] = useState('')
  const store = (next: View[]) => {
    setViews(next)
    try {
      localStorage.setItem(viewsKey, JSON.stringify(next))
    } catch {
      // Storage full or switched off: the views last until the tab closes.
    }
  }
  const save = () => {
    const v = { ...current, name: name.trim().slice(0, 60) }
    if (!v.name) return
    store(withView(views, v))
    onApply(v)
    setSaving(false)
  }
  const exportCSV = () => {
    const url = URL.createObjectURL(new Blob([toCSV(rows, shown)], { type: 'text/csv;charset=utf-8' }))
    const a = document.createElement('a')
    a.href = url
    a.download = `igloos-${new Date().toISOString().slice(0, 16).replace(/[-:]/g, '').replace('T', '-')}.csv`
    a.click()
    URL.revokeObjectURL(url)
  }
  return (
    <div className="live__viewbar" data-tour="live-views">
      <Select label="View" value={current.name} onChange={(e) => onApply(views.find((v) => v.name === e.target.value))}>
        <option value="">All igloos</option>
        {views.map((v) => (
          <option key={v.name}>{v.name}</option>
        ))}
      </Select>
      <Button
        onClick={() => {
          setName(current.name)
          setSaving(true)
        }}
      >
        Save view
      </Button>
      {current.name && (
        <Button
          variant="ghost"
          onClick={() => {
            store(views.filter((v) => v.name !== current.name))
            onApply(undefined)
          }}
        >
          Delete view
        </Button>
      )}
      <Button onClick={() => setChoosing(true)} data-tour="live-columns">
        Columns
      </Button>
      <Button onClick={exportCSV} data-tour="live-export">
        Export CSV
      </Button>
      <Dialog
        open={saving}
        onClose={() => setSaving(false)}
        title="Save view"
        footer={
          <>
            <Button variant="ghost" onClick={() => setSaving(false)}>
              Cancel
            </Button>
            <Button variant="primary" onClick={save} disabled={!name.trim()}>
              Save
            </Button>
          </>
        }
      >
        <form
          onSubmit={(e) => {
            e.preventDefault()
            save()
          }}
        >
          <TextField label="Name" value={name} onChange={(e) => setName(e.target.value)} maxLength={60} required autoComplete="off" help="Keeps the filters, sort and columns in this browser. A view with the same name is replaced." />
        </form>
      </Dialog>
      <Dialog open={choosing} onClose={() => setChoosing(false)} title="Columns" footer={<Button variant="primary" onClick={() => setChoosing(false)}>Done</Button>}>
        <fieldset className="live__columns">
          <legend>Show these columns</legend>
          {columns.map((c) => (
            <Checkbox
              key={c.key}
              label={c.label}
              checked={!current.hidden.includes(c.key)}
              disabled={fixedColumns.includes(c.key)}
              onChange={(e) => onHidden(e.target.checked ? current.hidden.filter((k) => k !== c.key) : [...current.hidden, c.key])}
            />
          ))}
        </fieldset>
      </Dialog>
    </div>
  )
}

function readViews(): string | null {
  try {
    return localStorage.getItem(viewsKey)
  } catch {
    return null
  }
}

function IglooTable(props: {
  snap: Snapshot
  rows: LiveIgloo[]
  shown: Column[]
  sort: { key: SortKey; descending: boolean }
  onSort: (s: { key: SortKey; descending: boolean }) => void
  onClear: () => void
  onOpen: (id: string) => void
}) {
  const { snap, rows, shown, sort, onSort, onClear, onOpen } = props
  const grid = { gridTemplateColumns: [...shown.map((c) => c.width), actionsWidth].join(' ') }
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
      <div role="table" aria-label="Igloos" aria-rowcount={rows.length + 1} className="live__table" style={{ minInlineSize: `${shown.reduce((sum, c) => sum + c.min, 0) + 8}rem` }}>
        <div role="rowgroup" className="live__head">
          <div role="row" aria-rowindex={1} className="live__row" style={grid}>
            {shown.map((c) => (
              <div role="columnheader" key={c.key} aria-sort={sort.key === c.key ? (sort.descending ? 'descending' : 'ascending') : 'none'} className={c.numeric ? 'live__num' : undefined}>
                <button type="button" onClick={() => onSort({ key: c.key, descending: sort.key === c.key ? !sort.descending : !!c.numeric })}>
                  {c.label}
                  <span aria-hidden="true">{sort.key === c.key ? (sort.descending ? ' ↓' : ' ↑') : ''}</span>
                </button>
              </div>
            ))}
            <div role="columnheader">
              <span className="visually-hidden">Actions</span>
            </div>
          </div>
        </div>
        <div role="rowgroup" style={{ blockSize: rows.length * rowHeight, position: 'relative' }}>
          {rows.slice(first, last).map((ig, i) => (
            <IglooRow key={ig.id} igloo={ig} history={snap.history[ig.id]} index={first + i} shown={shown} grid={grid} onOpen={onOpen} />
          ))}
        </div>
      </div>
    </div>
  )
}

function IglooRow(props: { igloo: LiveIgloo; history?: Snapshot['history'][string]; index: number; shown: Column[]; grid: { gridTemplateColumns: string }; onOpen: (id: string) => void }) {
  const { igloo: ig, history, index, shown, grid, onOpen } = props
  const alert = alertBadge(ig)
  const content: Record<SortKey, ReactNode> = {
    status: <StatusBadge tone={statusTone(ig.status as IglooStatus) ?? 'neutral'}>{liveStatus(ig.status)}</StatusBadge>,
    name: (
      <span className="live__name">
        <Link to={`/igloos/${ig.id}`}>{ig.name}</Link>
        {alert && (
          <Link to={`/admin/alerts?igloo=${ig.id}`} title={alert.title} aria-label={`${ig.name}: ${alert.title}`} className="live__alert">
            <StatusBadge tone={alert.tone}>{alert.label}</StatusBadge>
          </Link>
        )}
        {flags(ig).map((f) => (
          <StatusBadge key={f.label} tone={f.tone}>
            {f.label}
          </StatusBadge>
        ))}
      </span>
    ),
    owner: (
      <span className="live__owner">
        {ig.owner}
        {primaryGroup(ig) && <span className="live__muted">{primaryGroup(ig)}</span>}
      </span>
    ),
    kind: kindText(ig.kind) || '–',
    apps: ig.apps.join(', ') || '–',
    template: ig.template ? `${ig.template} ${ig.version}` : '–',
    node: (
      <>
        {ig.node || '–'}
        {ig.ip && <span className="live__muted"> {ig.ip}</span>}
      </>
    ),
    uptime: ig.status === 'running' ? durationText(ig.uptime) : '–',
    idle: ig.status === 'running' && ig.idle ? durationText(ig.idle) : '–',
    cpu: (
      <>
        <Spark values={history?.cpu} max={1} label="CPU over the last ten minutes" />
        {cpuText(ig)}
      </>
    ),
    memory: (
      <>
        <Spark values={history?.memory} max={ig.memoryMax ?? 0} label="Memory over the last ten minutes" />
        {memoryText(ig)}
      </>
    ),
    netIn: netText(ig.netIn),
    netOut: netText(ig.netOut),
    disk: diskText(ig),
    gpus: gpuCell(ig),
    sessions: sessionText(ig) || '–',
    jobs: ig.jobs.map((j) => j.name).join(', ') || '–',
    data: ig.dataSources.length ? (
      <span className="live__chips">
        {ig.dataSources.map((d) => (
          <span key={d.slug} className={`live__chip${d.prod ? ' live__chip--prod' : ''}`}>
            {d.name}
            {d.prod && <strong> PROD</strong>}
          </span>
        ))}
      </span>
    ) : (
      '–'
    ),
    sites: ig.sites.length ? <SiteChips sites={ig.sites} /> : '–',
  }
  return (
    <div role="row" aria-rowindex={index + 2} className="live__row" style={{ ...grid, position: 'absolute', insetBlockStart: index * rowHeight, blockSize: rowHeight }}>
      {shown.map((c) => (
        <div role="cell" key={c.key} className={c.numeric ? 'live__num' : undefined}>
          {content[c.key]}
        </div>
      ))}
      <div role="cell">
        <Button variant="ghost" aria-label={`Details and actions for ${ig.name}`} onClick={() => onOpen(ig.id)}>
          Details
        </Button>
      </div>
    </div>
  )
}

const exposureIcon = { private: 'lock', iglu_users: 'people', firm: 'globe' } as const

/** A row's hosted sites as chips: exposure icon, status dot and name; each opens the site with the admin's own rights (spec §19.5). */
function SiteChips({ sites }: { sites: LiveIgloo['sites'] }) {
  return (
    <span className="live__chips">
      {sites.map((s) => {
        const state = stateOf(s.state)
        const label = `${s.name}: ${state.label}, ${exposureNames[s.exposure]}`
        const inner = (
          <>
            <Icon name={exposureIcon[s.exposure]} />
            <span className={`live__site-dot live__site-dot--${state.tone}`} aria-hidden="true" />
            {s.name}
          </>
        )
        return s.address ? (
          <a key={s.id} className="live__chip" href={s.address} target="_blank" rel="noopener noreferrer" aria-label={`Open ${label} in a new tab`} title={label}>
            {inner}
          </a>
        ) : (
          <span key={s.id} className="live__chip" title={label} aria-label={label}>
            {inner}
          </span>
        )
      })}
    </span>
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

function EventsFeed({ events }: { events: LiveEvent[] }) {
  return (
    <aside className="live__events" aria-labelledby="live-events" data-tour="live-events">
      <h2 id="live-events">Events</h2>
      {events.length === 0 ? (
        <p className="live__muted">Lifecycle changes, alerts, approvals, change requests, freezes, quarantines and site changes appear here as they happen while the page is open.</p>
      ) : (
        <ol className="rows" aria-label="Events" aria-live="polite">
          {events.map((e) => (
            <li key={`${e.at}-${e.kind}-${e.name}-${e.to}-${e.action}-${e.id}`}>
              <div className="rows__title">
                <Link to={eventLink(e)}>{eventText(e)}</Link>
              </div>
              <div className="rows__meta">
                <Time at={e.at} exact>{timeOnly.format(new Date(e.at))}</Time>
              </div>
            </li>
          ))}
        </ol>
      )}
    </aside>
  )
}
