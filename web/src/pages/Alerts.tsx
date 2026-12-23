import { Fragment, useState, type ReactNode } from 'react'
import { Link, useLocation, useOutletContext, useParams, useSearchParams } from 'react-router'
import { getJSON, sendJSON, type Me } from '../api/client'
import { Button, Checkbox, Dialog, EmptyState, ErrorState, LineChart, Select, Skeleton, StatusBadge, Time } from '../components'
import { dateFormat } from '../time'
import {
  actionNames,
  actionStatus,
  alertsPath,
  chartOf,
  countsText,
  isClosed,
  limitText,
  minutesText,
  outcomeText,
  pointText,
  severities,
  severityNames,
  severityTone,
  statusNames,
  usualText,
  valueText,
  type Alert,
  type AlertDetail,
  type AlertPage,
  type AnomalyRules,
} from './alertView'
import { liveStatus } from './liveView'
import { QuarantineForm } from './Quarantine'
import { stepUp } from './roleDraft'
import './shell.css'
import { StepUp } from './StepUp'
import { refusal, useChange } from './useChange'
import { useLoad } from './useLoad'

const when = dateFormat({ dateStyle: 'medium', timeStyle: 'short' }).format
const clock = dateFormat({ day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' }, 'en-GB').format
const noAccess = <ErrorState title="You don’t have access to alerts">Reading them needs the alerts.read permission.</ErrorState>

/** The two halves of the alerts pages: what was raised, and the rules that raise it. */
export function AlertTabs({ current }: { current: 'alerts' | 'rules' }) {
  return (
    <nav className="tabs" aria-label="Alerts and rules" data-tour="alerts-tabs">
      <Link to="/admin/alerts" aria-current={current === 'alerts' ? 'page' : undefined}>
        Alerts
      </Link>
      <Link to="/admin/alerts/rules" aria-current={current === 'rules' ? 'page' : undefined} data-tour="alerts-rules-tab">
        Rules
      </Link>
    </nav>
  )
}

/** Admin → Alerts (spec §17.4): what the anomaly rules noticed, filtered by the page's address. */
export function Alerts() {
  const me = useOutletContext<Me>()
  const [filters, setFilters] = useSearchParams()
  const rules = useLoad(() => getJSON<AnomalyRules>('/api/admin/anomaly-rules'))
  const set = (name: string, value: string) => {
    // The address, not `filters`: that one still holds a filter changed just before, until the page is drawn again.
    const next = new URLSearchParams(window.location.search)
    if (value) next.set(name, value)
    else next.delete(name)
    setFilters(next, { replace: true })
  }
  return (
    <main className="page">
      <h1>Alerts</h1>
      <p className="page__hint">What the anomaly rules noticed about the people your role reaches. You never see an alert about yourself.</p>
      {me.permissions.includes('alerts.read') ? (
        <>
          <AlertTabs current="alerts" />
          <div className="filters" data-tour="alerts-filters">
            <Select label="Status" value={filters.get('status') ?? ''} onChange={(e) => set('status', e.target.value)}>
              <option value="">Not closed yet</option>
              {Object.entries(statusNames).map(([id, name]) => (
                <option key={id} value={id}>
                  {name}
                </option>
              ))}
              <option value="all">All</option>
            </Select>
            <Select label="Severity" value={filters.get('severity') ?? ''} onChange={(e) => set('severity', e.target.value)}>
              <option value="">Any</option>
              {severities.map((s) => (
                <option key={s} value={s}>
                  {severityNames[s]}
                </option>
              ))}
            </Select>
            <Select label="Rule" value={filters.get('rule') ?? ''} onChange={(e) => set('rule', e.target.value)}>
              <option value="">Any</option>
              {rules.status === 'ready' &&
                rules.data.rules.map((r) => (
                  <option key={r.id} value={r.id}>
                    {r.name}
                  </option>
                ))}
            </Select>
            <Checkbox label="Given to me" checked={filters.has('mine')} onChange={(e) => set('mine', e.target.checked ? '1' : '')} />
          </div>
          <AlertList key={filters.toString()} filters={filters} me={me} set={set} />
        </>
      ) : (
        noAccess
      )}
    </main>
  )
}

function AlertList({ filters, me, set }: { filters: URLSearchParams; me: Me; set: (name: string, value: string) => void }) {
  const loaded = useLoad(() => getJSON<AlertPage>(alertsPath(filters, me.id)))
  const [older, setOlder] = useState<{ alerts: Alert[]; next?: string }>()
  const [more, setMore] = useState<'idle' | 'busy' | 'failed'>('idle')
  if (loaded.status === 'loading') return <Skeleton label="Loading alerts" lines={8} />
  if (loaded.status === 'error')
    return loaded.error.status === 403 ? (
      noAccess
    ) : (
      <ErrorState title="Unable to load alerts" onRetry={loaded.retry}>
        {loaded.error.detail || 'Check your connection and try again.'}
      </ErrorState>
    )
  const alerts = [...loaded.data.alerts, ...(older?.alerts ?? [])]
  const next = older ? older.next : loaded.data.next_before
  const loadMore = () => {
    setMore('busy')
    getJSON<AlertPage>(alertsPath(filters, me.id, next)).then(
      (page) => {
        setOlder({ alerts: [...(older?.alerts ?? []), ...page.alerts], next: page.next_before })
        setMore('idle')
      },
      () => setMore('failed'),
    )
  }
  const narrowed = [...filters.keys()].length > 0
  return (
    <>
      {filters.has('user') && <OnlyAbout what={alerts.find((a) => a.person)?.person?.name ?? 'one person'} clear={() => set('user', '')} />}
      {filters.has('igloo') && <OnlyAbout what={alerts.find((a) => a.igloo)?.igloo?.name ?? 'one igloo'} clear={() => set('igloo', '')} />}
      <p className="page__hint" role="status" data-tour="alerts-counts">
        Not closed yet: {countsText(loaded.data.unresolved)}.
      </p>
      {alerts.length === 0 ? (
        narrowed ? (
          <EmptyState title="No alerts match">Choose other filters, or show all alerts.</EmptyState>
        ) : (
          <EmptyState title="No alerts wait for you">The rules look every minute. Closed alerts are under Status.</EmptyState>
        )
      ) : (
        <ul className="rows" aria-label="Alerts" data-tour="alerts-list">
          {alerts.map((a) => (
            <AlertRow key={a.id} alert={a} />
          ))}
        </ul>
      )}
      {next && (
        <div className="audit__more">
          <Button onClick={loadMore} loading={more === 'busy'}>
            Show older alerts
          </Button>
          {more === 'failed' && (
            <p className="notice notice--error" role="alert">
              Unable to load older alerts. Check your connection and try again.
            </p>
          )}
        </div>
      )}
    </>
  )
}

function OnlyAbout({ what, clear }: { what: string; clear: () => void }) {
  return (
    <p className="notice">
      Only alerts about {what}.{' '}
      <Button variant="ghost" onClick={clear}>
        Show everyone’s
      </Button>
    </p>
  )
}

function AlertRow({ alert: a }: { alert: Alert }) {
  return (
    <li>
      <div className="rows__title">
        <StatusBadge tone={severityTone[a.severity]}>{severityNames[a.severity]}</StatusBadge>
        <Link to={`/admin/alerts/${a.id}`}>{a.rule.name}</Link>
        {a.status !== 'open' && <span className="rows__source">{statusNames[a.status]}</span>}
      </div>
      <p className="settings__help">{a.summary}</p>
      <div className="rows__meta">
        {a.person && <span>{a.person.name}</span>}
        {a.igloo && <span className="rows__long">{a.igloo.name}</span>}
        {a.team && <span>{a.team.name}</span>}
        <span>
          {a.count > 1 ? `${a.count.toLocaleString()} times, last ` : ''}
          <Time at={a.last_at}>{when(a.last_at)}</Time>
        </span>
        {a.assignee && <span>Given to {a.assignee.name}</span>}
      </div>
    </li>
  )
}

/** Admin → Alerts → one alert: its evidence, and what to do about it. */
export function AlertPageView() {
  const { id = '' } = useParams()
  return <AlertView key={id} id={id} />
}

const back = (
  <Link to="/admin/alerts" className="page__back">
    All alerts
  </Link>
)

function AlertView({ id }: { id: string }) {
  const me = useOutletContext<Me>()
  const loaded = useLoad(() => getJSON<AlertDetail>(`/api/admin/alerts/${encodeURIComponent(id)}`))
  if (loaded.status !== 'ready') {
    return (
      <main className="page">
        {back}
        {loaded.status === 'loading' ? (
          <Skeleton label="Loading the alert" lines={10} />
        ) : loaded.error.status === 403 ? (
          noAccess
        ) : loaded.error.status === 404 || loaded.error.status === 400 ? (
          <ErrorState title="No such alert">It may be about someone your role does not reach, or older than Iglu keeps closed alerts.</ErrorState>
        ) : (
          <ErrorState title="Unable to load the alert" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        )}
      </main>
    )
  }
  const a = loaded.data
  return (
    <main className="page">
      {back}
      <h1>{a.rule.name}</h1>
      <div className="rows__title" data-tour="alert-status">
        <StatusBadge tone={severityTone[a.severity]}>{severityNames[a.severity]}</StatusBadge>
        <StatusBadge tone={isClosed(a) ? 'done' : 'neutral'}>{statusNames[a.status]}</StatusBadge>
      </div>
      <p>{a.summary}</p>
      {!isClosed(a) && <Handle alert={a} me={me} changed={loaded.refresh} />}
      {a.note && (
        <p className="notice" data-tour="alert-note">
          {a.status_by ? `${a.status_by.name}: ` : ''}
          {a.note}
        </p>
      )}
      <Facts alert={a} me={me} />
      <Measured evidence={a.evidence} />
      {a.actions.length > 0 && (
        <section aria-labelledby="alert-actions" data-tour="alert-actions">
          <h2 id="alert-actions">What the rule did</h2>
          <ul className="rows" aria-label="What the rule did">
            {a.actions.map((x) => (
              <li key={x.action}>
                <div className="rows__title">{actionNames[x.action]}</div>
                <div className="rows__meta">
                  <span>{actionStatus(x, clock)}</span>
                </div>
              </li>
            ))}
          </ul>
        </section>
      )}
    </main>
  )
}

function Facts({ alert: a, me }: { alert: AlertDetail; me: Me }) {
  const may = (p: string) => me.permissions.includes(p)
  const facts: [string, ReactNode][] = [
    ...(a.person ? [['Person', <Link to={`/admin/alerts?status=all&user=${a.person.id}`}>{a.person.name}</Link>] as [string, ReactNode]] : []),
    ...(a.igloo
      ? [
          [
            'Igloo',
            <>
              {a.igloo.status ? <Link to={`/igloos/${a.igloo.id}`}>{a.igloo.name}</Link> : a.igloo.name}
              {a.igloo.status ? ` (${liveStatus(a.igloo.status).toLowerCase()})` : ' (deleted)'}
            </>,
          ] as [string, ReactNode],
        ]
      : []),
    ...(a.team ? [['Team', may('groups.read') ? <Link to={`/admin/groups/${a.team.id}`}>{a.team.name}</Link> : a.team.name] as [string, ReactNode]] : []),
    ['First seen', <Time at={a.first_at}>{when(a.first_at)}</Time>],
    ['Last seen', <Time at={a.last_at}>{when(a.last_at)}</Time>],
    ['Fired', a.count === 1 ? 'Once' : `${a.count.toLocaleString()} times`],
    ['Given to', a.assignee?.name ?? 'Nobody'],
    ...(a.status_by ? [[statusNames[a.status], <>by {a.status_by.name}, {when(a.status_at)}</>] as [string, ReactNode]] : []),
    ['Rule', <Link to={`/admin/alerts/rules/${a.rule.id}`}>{a.rule.name}</Link>],
  ]
  return (
    <dl className="facts" data-tour="alert-facts">
      {facts.map(([name, value]) => (
        <Fragment key={name}>
          <dt>{name}</dt>
          <dd>{value}</dd>
        </Fragment>
      ))}
    </dl>
  )
}

function Measured({ evidence: e }: { evidence: AlertDetail['evidence'] }) {
  const chart = chartOf(e)
  const usual = usualText(e)
  return (
    <section aria-labelledby="alert-evidence" data-tour="alert-evidence">
      <h2 id="alert-evidence">Evidence</h2>
      <dl className="facts">
        <dt>Measured</dt>
        <dd>{e.label}</dd>
        <dt>Found</dt>
        <dd>{valueText(e.value, e.unit)}</dd>
        <dt>Rule’s limit</dt>
        <dd>{limitText(e.signal, e.unit, e.threshold, e.window_minutes)}</dd>
        {usual && (
          <>
            <dt>Usual</dt>
            <dd>{usual}</dd>
          </>
        )}
      </dl>
      {chart.times.length > 1 && (
        <LineChart
          title={`${e.label}${e.step_minutes ? `, each ${minutesText(e.step_minutes).replace(/^1 /, '')}` : ''}`}
          times={chart.times}
          series={[{ name: 'Measured', values: chart.values }]}
          max={e.unit === 'percent' ? 100 : 0}
          format={(n) => pointText(n, e.unit)}
          formatTime={clock}
        />
      )}
      {e.lines.length > 0 && (
        <>
          <h3>What was recorded</h3>
          <ul className="rows" aria-label="What was recorded">
            {e.lines.map((l, i) => (
              <li key={i}>
                <span className="rows__long">{l.what.replaceAll('_', ' ')}</span>
                <div className="rows__meta">
                  <span>{outcomeText(l)}</span>
                  <span>last {clock(l.at)}</span>
                </div>
              </li>
            ))}
          </ul>
        </>
      )}
    </section>
  )
}

type Doing = 'assign' | 'resolve' | 'false-positive' | 'quarantine'
type Draft = { doing: Doing; note: string; person: string }

const keptDraft = (kept: unknown): Draft | undefined => {
  const d = kept as Partial<Draft> | undefined
  return d && typeof d.note === 'string' && typeof d.person === 'string' && ['assign', 'resolve', 'false-positive', 'quarantine'].includes(d.doing ?? '') ? (d as Draft) : undefined
}

/** Acknowledge, assign, close or quarantine (spec §17.4), for those whose role allows each. */
function Handle({ alert: a, me, changed }: { alert: AlertDetail; me: Me; changed: () => void }) {
  const { pathname } = useLocation()
  const [draft, setDraft] = useState<Draft | undefined>(() => keptDraft(stepUp.take(sessionStorage, pathname)))
  const [notice, setNotice] = useState('')
  const [signIn, setSignIn] = useState(false)
  const close = () => setDraft(undefined)
  const change = useChange(() => {
    close()
    changed()
  }, close)
  const may = (p: string) => me.permissions.includes(p)
  const send = (action: string, body?: unknown) => {
    setNotice('')
    change.run(() => sendJSON('POST', `/api/admin/alerts/${a.id}/${action}`, body))
  }
  const start = (doing: Doing) => {
    setNotice('')
    setDraft({ doing, note: '', person: a.assignee?.id ?? '' })
  }
  const quarantinable = a.igloo?.status && a.igloo.status !== 'deleting' && (may('igloos.quarantine') || may('igloos.control'))
  if (!may('alerts.manage') && !quarantinable) return null
  const said = change.error && (
    <p className="notice notice--error" role="alert">
      {refusal(change.error)}
    </p>
  )
  return (
    <>
      <div className="page__actions" role="group" aria-label="Actions" data-tour="alert-handle">
        {may('alerts.manage') && (
          <>
            {a.status === 'open' && (
              <Button variant="primary" loading={change.busy && !draft} onClick={() => send('ack')} data-tour="alert-ack">
                Acknowledge
              </Button>
            )}
            <Button onClick={() => start('assign')}>Give to someone</Button>
            <Button onClick={() => start('resolve')} data-tour="alert-resolve">
              Resolve
            </Button>
            <Button onClick={() => start('false-positive')}>Mark as a false positive</Button>
          </>
        )}
        {quarantinable && (
          <Button variant="danger" onClick={() => start('quarantine')} data-tour="alert-quarantine">
            Quarantine the igloo
          </Button>
        )}
      </div>
      {!draft && said}
      {notice && (
        <p className="notice" role="status">
          {notice}
        </p>
      )}
      {draft?.doing === 'quarantine' && a.igloo && (
        <QuarantineForm
          igloo={a.igloo}
          owner={a.person?.name ?? 'its owner'}
          onCancel={close}
          onStepUp={() => setSignIn(true)}
          onDone={(text) => {
            close()
            setNotice(text)
            changed()
          }}
        />
      )}
      {draft?.doing === 'assign' && (
        <Dialog
          open
          onClose={close}
          title="Give this alert to someone"
          footer={
            <>
              <Button onClick={close}>Cancel</Button>
              <Button variant="primary" loading={change.busy} onClick={() => send('assign', draft.person ? { user: draft.person } : {})}>
                Save
              </Button>
            </>
          }
        >
          <Assignees alert={a} value={draft.person} onChange={(person) => setDraft({ ...draft, person })} />
          {said}
        </Dialog>
      )}
      {(draft?.doing === 'resolve' || draft?.doing === 'false-positive') && (
        <Dialog
          open
          onClose={close}
          title={draft.doing === 'resolve' ? 'Resolve this alert' : 'Mark this alert as a false positive'}
          footer={
            <>
              <Button onClick={close}>Cancel</Button>
              <Button variant="primary" loading={change.busy} disabled={draft.doing === 'resolve' && !draft.note.trim()} onClick={() => send(draft.doing, { note: draft.note.trim() })} data-tour="alert-close">
                {draft.doing === 'resolve' ? 'Resolve' : 'Mark as a false positive'}
              </Button>
            </>
          }
        >
          <p>
            {draft.doing === 'resolve'
              ? 'It leaves the list of alerts to look at. If the rule fires again after its cooldown, it raises a new one.'
              : 'Nothing was wrong. After several about the same group, Iglu suggests exempting that group from the rule.'}
          </p>
          <label className="field">
            <span className="field__label">{draft.doing === 'resolve' ? 'What it was, and what you did' : 'Note'}</span>
            <textarea className="field__input field__input--area" rows={4} maxLength={2000} value={draft.note} onChange={(e) => setDraft({ ...draft, note: e.target.value })} required={draft.doing === 'resolve'} />
            <span className="field__help">{draft.doing === 'resolve' ? 'Kept with the alert.' : 'Optional. Kept with the alert.'}</span>
          </label>
          {said}
        </Dialog>
      )}
      <StepUp
        open={change.askSignIn || signIn}
        onClose={() => {
          change.closeSignIn()
          setSignIn(false)
        }}
        draft={draft}
      />
    </>
  )
}

/** Those who may handle this alert: their role reaches its person, and it is not about them. */
function Assignees({ alert: a, value, onChange }: { alert: AlertDetail; value: string; onChange: (id: string) => void }) {
  const loaded = useLoad(() => getJSON<{ people: { id: string; name: string }[] }>(`/api/admin/alerts/${a.id}/assignees`))
  if (loaded.status === 'loading') return <Skeleton label="Loading people" lines={2} />
  if (loaded.status === 'error')
    return (
      <ErrorState title="Unable to load people" onRetry={loaded.retry}>
        {loaded.error.detail || 'Check your connection and try again.'}
      </ErrorState>
    )
  return (
    <Select label="Person" help="Those whose role lets them handle this alert. They get a notification." value={value} onChange={(e) => onChange(e.target.value)} data-tour="alert-assignee">
      <option value="">Nobody</option>
      {loaded.data.people.map((p) => (
        <option key={p.id} value={p.id}>
          {p.name}
        </option>
      ))}
    </Select>
  )
}
