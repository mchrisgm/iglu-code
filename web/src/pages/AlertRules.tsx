import { useId, useState } from 'react'
import { Link, useLocation, useNavigate, useOutletContext, useParams, useSearchParams } from 'react-router'
import { getJSON, sendJSON, type Me } from '../api/client'
import { Button, Checkbox, Dialog, EmptyState, ErrorState, Select, Skeleton, StatusBadge, TextField } from '../components'
import { AlertTabs } from './Alerts'
import { actionNames, bodyOf, conditionText, draftOfRule, keptRule, minutesText, missingNumber, severities, severityNames, severityTone, type AnomalyRule, type AnomalyRules, type AnomalySignal, type RuleDraft } from './alertView'
import { idFrom } from './egressSetView'
import { ScopeGroups } from './GiveRole'
import { ObjectTabs } from './History'
import { stepUp } from './roleDraft'
import './shell.css'
import { StepUp } from './StepUp'
import { refusal, useChange } from './useChange'
import { useGroups } from './useGroups'
import { useLoad } from './useLoad'

const manage = 'alerts.manage'
const plural = new Intl.PluralRules('en')
const back = (
  <Link to="/admin/alerts/rules" className="page__back">
    All rules
  </Link>
)
const noAccess = <ErrorState title="You don’t have access to anomaly rules">Reading them needs the alerts.read permission.</ErrorState>
const names = (groups: { name: string }[]) => groups.map((g) => g.name).join(', ')

/** Admin → Alerts → Rules (spec §17.2): what raises alerts, each checked every minute. */
export function AlertRules() {
  const me = useOutletContext<Me>()
  const loaded = useLoad(() => getJSON<AnomalyRules>('/api/admin/anomaly-rules'))
  return (
    <main className="page">
      <div className="page__section-header">
        <h1>Anomaly rules</h1>
        {me.permissions.includes(manage) && (
          <Link to="/admin/alerts/rules/new" className="btn btn--primary" data-tour="alert-rules-new">
            New rule
          </Link>
        )}
      </div>
      <p className="page__hint">Each rule is checked every minute. When it fires it raises an alert, tells the people who handle alerts, and does what else it says.</p>
      {me.permissions.includes('alerts.read') && <AlertTabs current="rules" />}
      {loaded.status === 'loading' && <Skeleton label="Loading rules" lines={8} />}
      {loaded.status === 'error' &&
        (loaded.error.status === 403 ? (
          noAccess
        ) : (
          <ErrorState title="Unable to load the rules" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        ))}
      {loaded.status === 'ready' &&
        (loaded.data.rules.length === 0 ? (
          <EmptyState title="No rules">Add one to be told when an igloo does something unusual.</EmptyState>
        ) : (
          <ul className="rows" aria-label="Rules" data-tour="alert-rules-list">
            {loaded.data.rules.map((r) => (
              <RuleRow key={r.id} rule={r} all={loaded.data} canEdit={me.permissions.includes(manage)} />
            ))}
          </ul>
        ))}
    </main>
  )
}

function RuleRow({ rule: r, all, canEdit }: { rule: AnomalyRule; all: AnomalyRules; canEdit: boolean }) {
  const signal = all.signals.find((s) => s.id === r.signal)
  const does = r.actions.filter((a) => a !== 'alert').map((a) => actionNames[a].toLowerCase())
  return (
    <li>
      <div className="rows__title">
        <Link to={`/admin/alerts/rules/${r.id}`}>{r.name}</Link>
        <StatusBadge tone={severityTone[r.severity]}>{severityNames[r.severity]}</StatusBadge>
        {!r.enabled && <StatusBadge tone="neutral">Off</StatusBadge>}
      </div>
      {signal && (
        <p className="settings__help">
          {signal.label}: {conditionText(r, signal).replace(/^./, (c) => c.toLowerCase())}.
        </p>
      )}
      <div className="rows__meta">
        {does.length > 0 && <span>Also: {does.join(', ')}</span>}
        {r.scope_groups.length > 0 && <span>Only {names(r.scope_groups)}</span>}
        {r.exempt_groups.length > 0 && <span>Not {names(r.exempt_groups)}</span>}
        {!r.builtin && <span>Added here</span>}
      </div>
      {all.suggestions
        .filter((s) => s.rule === r.id)
        .map((s) => (
          <p key={s.group.id} className="notice" data-tour="alert-rule-suggestion">
            {s.false_alarms} of its {s.alerts} {plural.select(s.alerts) === 'one' ? 'alert' : 'alerts'} about {s.group.name} in the last 90 days were false positives.
            {canEdit && (
              <>
                {' '}
                <Link to={`/admin/alerts/rules/${r.id}?exempt=${s.group.id}`}>Exempt {s.group.name}</Link>
              </>
            )}
          </p>
        ))}
    </li>
  )
}

/** Admin → Alerts → Rules → one rule, or a new one. */
export function AlertRulePage() {
  const { id = 'new' } = useParams()
  return <RuleView key={id} id={id} />
}

function RuleView({ id }: { id: string }) {
  // The list also has what each signal takes, which the form is made of.
  const loaded = useLoad(() => getJSON<AnomalyRules>('/api/admin/anomaly-rules'))
  if (loaded.status !== 'ready') {
    return (
      <main className="page">
        {back}
        {loaded.status === 'loading' ? (
          <Skeleton label="Loading the rule" lines={8} />
        ) : loaded.error.status === 403 ? (
          noAccess
        ) : (
          <ErrorState title="Unable to load the rule" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        )}
      </main>
    )
  }
  const rule = loaded.data.rules.find((r) => r.id === id)
  if (!rule && id !== 'new')
    return (
      <main className="page">
        {back}
        <ErrorState title="No such rule">It may have been deleted. The alerts it raised are still in the list of alerts.</ErrorState>
      </main>
    )
  return <RuleEditor key={rule?.version ?? 0} rule={rule} signals={loaded.data.signals} onSaved={loaded.retry} />
}

function RuleEditor({ rule, signals, onSaved }: { rule?: AnomalyRule; signals: AnomalySignal[]; onSaved: () => void }) {
  const me = useOutletContext<Me>()
  const navigate = useNavigate()
  const { pathname } = useLocation()
  const [params, setParams] = useSearchParams()
  const canEdit = me.permissions.includes(manage)
  const suggested = canEdit && rule ? params.get('exempt') : null
  const signalOf = (id: string) => signals.find((s) => s.id === id) ?? signals[0]
  const [kept] = useState(() => keptRule(stepUp.take(sessionStorage, pathname)))
  const [draft, setDraft] = useState<RuleDraft | undefined>(() => {
    if (kept || !rule) return kept ?? draftOfRule(undefined, signals[0])
    const now = draftOfRule(rule, signalOf(rule.signal))
    return suggested ? { ...now, exempt: [...new Set([...now.exempt, suggested])] } : undefined
  })
  const [missing, setMissing] = useState<string>()
  const [deleting, setDeleting] = useState(false)
  const discard = () => {
    setDraft(undefined)
    setMissing(undefined)
    if (suggested) setParams({}, { replace: true })
  }
  const change = useChange(
    () => {
      if (deleting) navigate('/admin/alerts/rules')
      else if (!rule) navigate(`/admin/alerts/rules/${draft?.id}`, { replace: true })
      else {
        discard()
        onSaved()
      }
    },
    () => (setDeleting(false), rule ? discard() : navigate('/admin/alerts/rules')),
  )
  const signal = signalOf(draft?.signal ?? rule?.signal ?? '')
  const save = () => {
    if (!draft) return
    const left = missingNumber(draft, signal)
    setMissing(left)
    if (left) return
    const body = bodyOf(draft, signal)
    change.run(() => (rule ? sendJSON('PUT', `/api/admin/anomaly-rules/${rule.id}`, { ...body, version: rule.version }) : sendJSON('POST', '/api/admin/anomaly-rules', { ...body, id: draft.id, signal: draft.signal })))
  }
  const field = typeof change.error?.details.field === 'string' ? change.error.details.field : ''
  const failed = (name: string) => (missing === name ? 'Enter a number.' : field === name ? change.error?.detail : undefined)
  const loose = change.error && !fieldsShown(signal).includes(field)
  return (
    <main className="page">
      {back}
      <div className="page__section-header">
        <h1>{rule ? rule.name : 'New rule'}</h1>
        {rule && !draft && canEdit && (
          <div className="settings__actions">
            {!rule.builtin && <Button onClick={() => setDeleting(true)}>Delete</Button>}
            <Button variant="primary" onClick={() => setDraft(draftOfRule(rule, signal))} data-tour="alert-rule-edit">
              Edit
            </Button>
          </div>
        )}
      </div>
      {rule && <ObjectTabs kind="anomaly_rule" id={rule.id} current="details" />}
      {kept && (
        <p className="notice" role="status">
          You’re signed in again. Your changes are back: check them and save.
        </p>
      )}
      {draft && suggested && (
        <p className="notice" role="status">
          The group is added to those the rule leaves out. Save the rule to exempt it.
        </p>
      )}
      {draft ? <RuleForm draft={draft} isNew={!rule} signals={signals} signal={signal} me={me} known={[...(rule?.scope_groups ?? []), ...(rule?.exempt_groups ?? [])]} failed={failed} onChange={setDraft} /> : rule && <RuleFacts rule={rule} signal={signal} />}
      {change.error && (loose || !draft) && (
        <p className="notice notice--error" role="alert">
          {refusal(change.error)}
        </p>
      )}
      {draft && (
        <div className="savebar" role="region" aria-label="Unsaved rule">
          <span>{rule ? 'Unsaved changes' : 'New rule, not saved'}</span>
          <Button onClick={() => (rule ? discard() : navigate('/admin/alerts/rules'))}>{rule ? 'Discard' : 'Cancel'}</Button>
          <Button variant="primary" loading={change.busy} onClick={save} data-tour="alert-rule-save">
            {rule ? 'Save rule' : 'Create rule'}
          </Button>
        </div>
      )}
      {deleting && rule && (
        <Dialog
          open
          onClose={() => setDeleting(false)}
          title={`Delete ${rule.name}`}
          footer={
            <>
              <Button onClick={() => setDeleting(false)}>Cancel</Button>
              <Button variant="danger" loading={change.busy} onClick={() => change.run(() => sendJSON('DELETE', `/api/admin/anomaly-rules/${rule.id}`))}>
                Delete rule
              </Button>
            </>
          }
        >
          <p>It stops raising alerts. The alerts it raised stay. You can bring it back from its history.</p>
        </Dialog>
      )}
      <StepUp open={change.askSignIn} onClose={change.closeSignIn} draft={draft} />
    </main>
  )
}

/** The fields the form shows an error beside, by the names the server uses. */
const fieldsShown = (signal: AnomalySignal) => ['name', 'id', 'description', 'threshold', 'window_minutes', 'cooldown_minutes', 'scope_groups', 'exempt_groups', ...signal.fields]

function RuleFacts({ rule: r, signal }: { rule: AnomalyRule; signal: AnomalySignal }) {
  const c = r.condition
  const lists: [string, string[] | undefined][] = [
    ['Hosts', c.hosts],
    ['Keywords', c.keywords],
  ]
  return (
    <>
      {r.description && <p className="page__hint">{r.description}</p>}
      <div className="rows__title">
        <StatusBadge tone={severityTone[r.severity]}>{severityNames[r.severity]}</StatusBadge>
        <StatusBadge tone={r.enabled ? 'running' : 'neutral'}>{r.enabled ? 'On' : 'Off'}</StatusBadge>
      </div>
      <dl className="facts" data-tour="alert-rule-facts">
        <dt>Measures</dt>
        <dd>{signal.label}</dd>
        <dt>Fires</dt>
        <dd>{conditionText(r, signal)}</dd>
        <dt>Then</dt>
        <dd>
          {['Raises an alert', ...r.actions.filter((a) => a !== 'alert').map((a) => actionNames[a].toLowerCase() + (a === 'stop' && c.stop_after_minutes ? ` if it still fires after ${minutesText(c.stop_after_minutes)}` : ''))].join('; ')}
        </dd>
        <dt>Same thing again</dt>
        <dd>Counted in the same alert for {minutesText(r.cooldown_minutes)}</dd>
        <dt>Watches</dt>
        <dd>{r.scope_groups.length ? names(r.scope_groups) : 'Everyone'}</dd>
        <dt>Leaves out</dt>
        <dd>{r.exempt_groups.length ? names(r.exempt_groups) : 'Nobody'}</dd>
        <dt>Version</dt>
        <dd>
          {r.version}
          {r.builtin ? ', came with Iglu' : ''}
        </dd>
      </dl>
      <p>
        <Link to={`/admin/alerts?status=all&rule=${r.id}`}>Alerts this rule raised</Link>
      </p>
      {lists.map(
        ([name, all]) =>
          all?.length && (
            <section key={name} aria-label={name}>
              <h2>{name}</h2>
              <ul className="rows" aria-label={name}>
                {all.map((x) => (
                  <li key={x}>
                    <code>{x}</code>
                  </li>
                ))}
              </ul>
            </section>
          ),
      )}
    </>
  )
}

const units = { percent: '%', gb: 'GB', count: 'times', times: 'times the usual', hours: 'hours' }
const classifications = ['public', 'internal', 'confidential', 'restricted']

type FormProps = {
  draft: RuleDraft
  isNew: boolean
  signals: AnomalySignal[]
  signal: AnomalySignal
  me: Me
  /** Groups the rule names already, for when the person may not list groups. */
  known: { id: string; name: string }[]
  failed: (field: string) => string | undefined
  onChange: (d: RuleDraft) => void
}

function RuleForm({ draft: d, isNew, signals, signal, me, known, failed, onChange }: FormProps) {
  const [idTouched, setIdTouched] = useState(false)
  const { groups } = useGroups(me)
  const listed = me.permissions.includes('groups.read') ? groups : [...new Map(known.map((g) => [g.id, g])).values()]
  const edit = (patch: Partial<RuleDraft>) => onChange({ ...d, ...patch })
  const takes = (field: string) => signal.fields.includes(field)
  const hours = Array.from({ length: 24 }, (_, h) => h)
  const minutes = (typed: string) => (Number.isInteger(Number(typed)) && Number(typed) >= 60 && Number(typed) % 60 === 0 ? `Minutes. ${typed} minutes is ${minutesText(Number(typed))}.` : 'Minutes.')
  return (
    <div className="page__form" data-tour="alert-rule-form">
      <TextField label="Name" value={d.name} maxLength={100} onChange={(e) => edit({ name: e.target.value, id: isNew && !idTouched ? idFrom(e.target.value) : d.id })} error={failed('name')} required />
      {isNew && (
        <TextField
          label="ID"
          value={d.id}
          maxLength={64}
          spellCheck={false}
          help="Alerts and exports name the rule by it. It can’t be changed later."
          onChange={(e) => {
            setIdTouched(true)
            edit({ id: e.target.value })
          }}
          error={failed('id')}
          required
        />
      )}
      <TextField label="Description" value={d.description} maxLength={500} help="Optional. Say what the alert means and what to check first." onChange={(e) => edit({ description: e.target.value })} error={failed('description')} />
      <Checkbox label="On" note="A rule that is off raises nothing, and the stops it was waiting for are dropped." checked={d.enabled} onChange={(e) => edit({ enabled: e.target.checked })} />

      <section aria-labelledby="rule-when">
        <h2 id="rule-when">When it fires</h2>
        {isNew ? (
          <Select
            label="Measures"
            value={d.signal}
            help="It can’t be changed later."
            // Another signal counts in another unit, so its form starts over but for what the rule is called and who it is about.
            onChange={(e) => onChange({ ...draftOfRule(undefined, signals.find((s) => s.id === e.target.value)!), id: d.id, name: d.name, description: d.description, severity: d.severity, scope: d.scope, exempt: d.exempt, enabled: d.enabled })}
            data-tour="alert-rule-signal"
          >
            {signals.map((s) => (
              <option key={s.id} value={s.id}>
                {s.label}
              </option>
            ))}
          </Select>
        ) : (
          <p>{signal.label}.</p>
        )}
        <TextField
          label={signal.id === 'gpu_idle' ? `Fires under (${units[signal.unit]})` : `Fires over (${units[signal.unit]})`}
          type="number"
          min={0}
          step="any"
          inputMode="decimal"
          value={d.threshold}
          help={signal.unit === 'count' ? '0 fires at the first one.' : undefined}
          onChange={(e) => edit({ threshold: e.target.value })}
          error={failed('threshold')}
          data-tour="alert-rule-threshold"
        />
        {signal.max_window_minutes > 0 && (
          <TextField label="Time looked at" type="number" min={1} max={signal.max_window_minutes} value={d.window} help={minutes(d.window)} onChange={(e) => edit({ window: e.target.value })} error={failed('window_minutes')} />
        )}
        {takes('no_interactive') && <Checkbox label="Only while nobody uses the igloo" checked={d.noInteractive} onChange={(e) => edit({ noInteractive: e.target.checked })} />}
        {takes('no_job') && <Checkbox label="Only while no job runs in it" checked={d.noJob} onChange={(e) => edit({ noJob: e.target.checked })} />}
        {takes('baseline_factor') && (
          <TextField label="Or this many times the usual" type="number" min={0} step="any" value={d.factor} help="The usual is a busy hour of the person’s last 14 days. 0 leaves this out." onChange={(e) => edit({ factor: e.target.value })} error={failed('baseline_factor')} />
        )}
        {takes('error_percent') && <TextField label="Or when more than this share of answers are errors (%)" type="number" min={0} max={99} step="any" value={d.errorPercent} help="0 leaves this out." onChange={(e) => edit({ errorPercent: e.target.value })} error={failed('error_percent')} />}
        {takes('new_place') && (
          <Checkbox label="Also at a sign-in from somewhere new for the person" note="A new country where Iglu has a GeoIP database, otherwise a new range of addresses." checked={d.newPlace} onChange={(e) => edit({ newPlace: e.target.checked })} />
        )}
        {takes('hosts') && <Lines label="Hosts" help="One per line. .example.com covers example.com and every host below it." value={d.hosts} error={failed('hosts')} onChange={(hosts) => edit({ hosts })} />}
        {takes('keywords') && (
          <Lines label="Keywords" help="One per line. Found whatever the case and the spacing, in igloos with command audit on." value={d.keywords} error={failed('keywords')} onChange={(keywords) => edit({ keywords })} />
        )}
        {takes('classifications') && (
          <fieldset className="checks">
            <legend>Data sources that are</legend>
            {failed('classifications') && <p className="field__error">{failed('classifications')}</p>}
            {classifications.map((c) => (
              <Checkbox key={c} label={c[0].toUpperCase() + c.slice(1)} checked={d.classifications.includes(c)} onChange={(e) => edit({ classifications: classifications.filter((x) => (x === c ? e.target.checked : d.classifications.includes(x))) })} />
            ))}
          </fieldset>
        )}
        {takes('patterns') && <Patterns chosen={d.patterns} error={failed('patterns')} onChange={(patterns) => edit({ patterns })} />}
        {takes('hours') && (
          <>
            {(['fromHour', 'toHour'] as const).map((key) => (
              <Select key={key} label={key === 'fromHour' ? 'Night starts' : 'Night ends'} value={d[key]} error={key === 'toHour' ? failed('hours') : undefined} onChange={(e) => edit({ [key]: e.target.value })}>
                {hours.map((h) => (
                  <option key={h} value={h}>
                    {String(h).padStart(2, '0')}:00
                  </option>
                ))}
              </Select>
            ))}
          </>
        )}
      </section>

      <section aria-labelledby="rule-then">
        <h2 id="rule-then">What it does</h2>
        <Select label="Severity" value={d.severity} help="Critical and high alerts also go to admins." onChange={(e) => edit({ severity: e.target.value as RuleDraft['severity'] })}>
          {severities.map((s) => (
            <option key={s} value={s}>
              {severityNames[s]}
            </option>
          ))}
        </Select>
        <fieldset className="checks" data-tour="alert-rule-actions">
          <legend>Besides raising an alert</legend>
          {signal.actions
            .filter((a) => a !== 'alert')
            .map((a) => (
              <Checkbox key={a} label={actionNames[a]} checked={d.actions.includes(a)} onChange={(e) => edit({ actions: e.target.checked ? [...d.actions, a] : d.actions.filter((x) => x !== a) })} />
            ))}
        </fieldset>
        {takes('stop_after_minutes') && d.actions.includes('stop') && (
          <TextField label="Wait before the stop" type="number" min={0} value={d.stopAfter} help={`${minutes(d.stopAfter)} The igloo stops only if the rule still fires then. 0 stops it at once.`} onChange={(e) => edit({ stopAfter: e.target.value })} error={failed('stop_after_minutes')} />
        )}
        <TextField label="Cooldown" type="number" min={1} value={d.cooldown} help={`${minutes(d.cooldown)} The same thing again in this time is counted in the same alert.`} onChange={(e) => edit({ cooldown: e.target.value })} error={failed('cooldown_minutes')} />
      </section>

      <section aria-labelledby="rule-who">
        <h2 id="rule-who">Who it watches</h2>
        <p className="page__hint">With no group chosen it watches everyone. A group counts with the groups below it.</p>
        <ScopeGroups groups={listed} chosen={d.scope} error={failed('scope_groups')} onChange={(scope) => edit({ scope })} legend="Only these groups" />
        <ScopeGroups groups={listed} chosen={d.exempt} error={failed('exempt_groups')} onChange={(exempt) => edit({ exempt })} legend="Leave out these groups" />
      </section>
    </div>
  )
}

function Lines({ label, help, value, error, onChange }: { label: string; help: string; value: string; error?: string; onChange: (text: string) => void }) {
  const id = useId()
  return (
    <div className="field">
      <label className="field__label" htmlFor={id}>
        {label}
      </label>
      <textarea id={id} className="field__input field__input--area field__input--pem" rows={6} value={value} onChange={(e) => onChange(e.target.value)} aria-invalid={error ? true : undefined} aria-describedby={`${id}-note`} spellCheck={false} maxLength={150_000} />
      <p id={`${id}-note`} className={error ? 'field__error' : 'field__help'}>
        {error ?? help}
      </p>
    </div>
  )
}

/** The DLP patterns of which one hit is enough (spec §16.1). */
function Patterns({ chosen, error, onChange }: { chosen: string[]; error?: string; onChange: (ids: string[]) => void }) {
  const loaded = useLoad(() => getJSON<{ patterns: { id: string; name: string }[] }>('/api/admin/dlp-patterns'))
  if (loaded.status === 'loading') return <Skeleton label="Loading DLP patterns" lines={2} />
  const patterns = loaded.status === 'ready' ? loaded.data.patterns : chosen.map((id) => ({ id, name: id }))
  return (
    <fieldset className="checks">
      <legend>Or when a file matches one of these DLP patterns</legend>
      {error && <p className="field__error">{error}</p>}
      {loaded.status === 'error' && <p className="field__help">Unable to list the patterns. Only those chosen are shown.</p>}
      {patterns.map((p) => (
        <Checkbox key={p.id} label={p.name} checked={chosen.includes(p.id)} onChange={(e) => onChange(e.target.checked ? [...chosen, p.id] : chosen.filter((x) => x !== p.id))} />
      ))}
    </fieldset>
  )
}
