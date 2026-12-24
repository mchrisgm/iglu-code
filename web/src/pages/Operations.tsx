import { useEffect, useState, type FormEvent } from 'react'
import { ApiError, getJSON, sendJSON, type AdminUser, type Group, type TemplateVersion } from '../api/client'
import { Button, Checkbox, ErrorState, Select, Skeleton, StatusBadge, TextField, Time } from '../components'
import { emptyFreeze, emptyStop, freezeRequest, stillCut, stopModes, stopProgress, stopRequest, type CutIgloo, type EmergencyStop, type Freeze, type FreezeForm, type StopForm } from './operationsView'
import { QuarantineSection, type Quarantined } from './Quarantine'
import './shell.css'
import { useLoad } from './useLoad'
import { dateFormat } from '../time'

const shortTime = dateFormat({ dateStyle: 'medium', timeStyle: 'short' }).format
const when = (at: string) => <Time at={at}>{shortTime(new Date(at))}</Time>
const failure = (e: unknown) => (e instanceof ApiError && e.detail) || 'That did not work. Check your connection and try again.'

/** What a scope can name; either list is empty when this admin may not read it. */
type Choices = { groups: { id: string; name: string }[]; templates: { id: string; name: string }[] }

const choices = (): Promise<Choices> =>
  Promise.all([
    getJSON<{ groups: Group[] }>('/api/admin/groups').then(
      (g) => g.groups.map(({ id, name }) => ({ id, name })),
      () => [],
    ),
    getJSON<{ templates: TemplateVersion[] }>('/api/admin/templates').then(
      (t) => [...new Map(t.templates.map((v) => [v.id, { id: v.id, name: v.team ? `${v.name} (team template)` : v.name }])).values()],
      () => [],
    ),
  ]).then(([groups, templates]) => ({ groups, templates }))

/** A list this admin may not read is null, so its section is left out. */
const unlessDenied = <T,>(p: Promise<T>): Promise<T | null> => p.catch((e) => (e instanceof ApiError && e.status === 403 ? null : Promise.reject(e)))

/** Admin → Operations: freezes, the emergency stop and quarantine (spec §15.1–15.2), each shown to those with its permission. */
export function Operations() {
  const loaded = useLoad(() =>
    Promise.all([
      unlessDenied(getJSON<{ freezes: Freeze[] }>('/api/admin/freeze')),
      unlessDenied(getJSON<{ stops: EmergencyStop[]; default_mode: StopForm['mode'] }>('/api/admin/emergency-stop')),
      choices(),
      unlessDenied(getJSON<{ igloos: Quarantined[]; stop_by_default: boolean }>('/api/admin/quarantine')),
      getJSON<{ permissions: string[] }>('/api/me'),
    ]),
  )
  const denied = loaded.status === 'ready' && !loaded.data[0] && !loaded.data[1] && !loaded.data[3]
  return (
    <main className="page">
      <h1>Operations</h1>
      <p className="page__hint">Controls for maintenance and emergencies. Everything here is audited.</p>
      {loaded.status === 'loading' && <Skeleton label="Loading operations" lines={6} />}
      {(denied || (loaded.status === 'error' && loaded.error.status === 403)) && (
        <ErrorState title="You don’t have access to operations">Freezing needs the ops.freeze permission, the emergency stop ops.emergency_stop, and quarantine igloos.quarantine or igloos.control.</ErrorState>
      )}
      {loaded.status === 'error' && loaded.error.status !== 403 && (
        <ErrorState title="Unable to load operations" onRetry={loaded.retry}>
          Check your connection and try again.
        </ErrorState>
      )}
      {loaded.status === 'ready' && loaded.data[0] && <Freezes freezes={loaded.data[0].freezes} choices={loaded.data[2]} reload={loaded.refresh} />}
      {loaded.status === 'ready' && loaded.data[1] && <EmergencyStops stops={loaded.data[1].stops} defaultMode={loaded.data[1].default_mode} choices={loaded.data[2]} reload={loaded.refresh} />}
      {loaded.status === 'ready' && loaded.data[3] && <QuarantineSection igloos={loaded.data[3].igloos} permissions={loaded.data[4].permissions} stopByDefault={loaded.data[3].stop_by_default} reload={loaded.refresh} />}
    </main>
  )
}

function Freezes({ freezes, choices, reload }: { freezes: Freeze[]; choices: Choices; reload: () => void }) {
  const names = Object.fromEntries([...choices.groups, ...choices.templates].map((c) => [c.id, c.name]))
  return (
    <>
      <section aria-labelledby="ops-freezes">
        <h2 id="ops-freezes">Freezes</h2>
        <p className="page__hint">While a freeze is on, igloos in its scope can’t be created, started or resumed. Running igloos carry on.</p>
        {freezes.length === 0 ? (
          <p className="notice">Nothing is frozen.</p>
        ) : (
          <ul className="rows" aria-label="Freezes" data-tour="ops-freezes">
            {freezes.map((f) => (
              <li key={f.id} className="rows__split">
                <div className="rows__grow">
                  <div className="rows__title">
                    <span>{f.message}</span>
                  </div>
                  <div className="rows__meta">
                    <span>{f.scope === 'all' ? 'Everyone' : (f.targets ?? []).map((t) => names[t] ?? t).join(', ')}</span>
                    {!f.in_force && <span>From {when(f.starts_at)}</span>}
                    {f.eta && <span>Expected to end {when(f.eta)}</span>}
                    {f.from_emergency_stop && <span>Left on by an emergency stop</span>}
                    {f.reason && <span>Reason: {f.reason}</span>}
                  </div>
                </div>
                <StatusBadge tone={f.in_force ? 'running' : 'neutral'}>{f.in_force ? 'In force' : 'Scheduled'}</StatusBadge>
                <Lift freeze={f} done={reload} />
              </li>
            ))}
          </ul>
        )}
      </section>
      <section aria-labelledby="ops-new-freeze">
        <h2 id="ops-new-freeze">Freeze</h2>
        <NewFreeze choices={choices} done={reload} />
      </section>
    </>
  )
}

function Lift({ freeze, done }: { freeze: Freeze; done: () => void }) {
  const [error, setError] = useState('')
  const lift = () => sendJSON('POST', `/api/admin/freeze/${freeze.id}/lift`).then(done, (e) => setError(failure(e)))
  return (
    <>
      <Button variant="secondary" onClick={lift} aria-label={`${freeze.in_force ? 'Lift' : 'Cancel'} the freeze “${freeze.message}”`}>
        {freeze.in_force ? 'Lift' : 'Cancel'}
      </Button>
      {error && (
        <p className="notice notice--error" role="alert">
          {error}
        </p>
      )}
    </>
  )
}

function NewFreeze({ choices, done }: { choices: Choices; done: () => void }) {
  const [form, setForm] = useState<FreezeForm>(emptyFreeze)
  const [sending, setSending] = useState(false)
  const [error, setError] = useState<{ field?: string; text: string }>()
  const edit = (change: Partial<FreezeForm>) => setForm((f) => ({ ...f, ...change }))
  const submit = (e: FormEvent) => {
    e.preventDefault()
    setError(undefined)
    setSending(true)
    sendJSON('POST', '/api/admin/freeze', freezeRequest(form))
      .then(
        () => {
          setForm(emptyFreeze)
          done()
        },
        (e) => setError({ field: e instanceof ApiError ? (e.details.field as string | undefined) : undefined, text: failure(e) }),
      )
      .finally(() => setSending(false))
  }
  const fieldError = (field: string) => (error?.field === field ? error.text : undefined)
  const options = form.scope === 'groups' ? choices.groups : form.scope === 'templates' ? choices.templates : []
  const toggle = (id: string, on: boolean) => edit({ targets: on ? [...form.targets, id] : form.targets.filter((t) => t !== id) })
  return (
    <form className="page__form" onSubmit={submit} aria-label="Freeze" data-tour="ops-new-freeze">
      <Select label="Scope" value={form.scope} onChange={(e) => edit({ scope: e.target.value as FreezeForm['scope'], targets: [] })}>
        <option value="all">Everyone</option>
        {choices.groups.length > 0 && <option value="groups">Chosen groups</option>}
        {choices.templates.length > 0 && <option value="templates">Chosen templates</option>}
      </Select>
      {options.length > 0 && (
        <fieldset className="checks">
          <legend>{form.scope === 'groups' ? 'Groups' : 'Templates'}</legend>
          {options.map((o) => (
            <Checkbox key={o.id} label={o.name} checked={form.targets.includes(o.id)} onChange={(e) => toggle(o.id, e.target.checked)} />
          ))}
          {fieldError('targets') && (
            <p className="notice notice--error" role="alert">
              {fieldError('targets')}
            </p>
          )}
        </fieldset>
      )}
      <TextField label="Message" help="One line. Everyone signed in sees it, and so does the status page." maxLength={280} required value={form.message} error={fieldError('message')} onChange={(e) => edit({ message: e.target.value })} />
      <TextField label="Expected end" type="datetime-local" help="Optional, shown with the message." value={form.eta} error={fieldError('eta')} onChange={(e) => edit({ eta: e.target.value })} />
      <TextField label="Start" type="datetime-local" help="Leave empty to freeze now." value={form.start} onChange={(e) => edit({ start: e.target.value })} />
      <TextField label="Reason" help="For the audit log." maxLength={500} required value={form.reason} error={fieldError('reason')} onChange={(e) => edit({ reason: e.target.value })} />
      {error && !error.field && (
        <p className="notice notice--error" role="alert">
          {error.text}
        </p>
      )}
      <div className="page__actions">
        <Button type="submit" variant="primary" loading={sending}>
          Freeze
        </Button>
      </div>
    </form>
  )
}

type Preview = { igloos: number; owners: number; confirm: string }

const scopeWords = (s: EmergencyStop, names: Record<string, string>) =>
  s.scope === 'all' ? 'Every igloo' : s.scope === 'tag' ? `Tag ${s.targets[0]}` : s.targets.map((t) => names[t] ?? t).join(', ')

function EmergencyStops({ stops, defaultMode, choices, reload }: { stops: EmergencyStop[]; defaultMode: StopForm['mode']; choices: Choices; reload: () => void }) {
  const [people, setPeople] = useState<Record<string, string>>({})
  const names = { ...Object.fromEntries([...choices.groups, ...choices.templates].map((c) => [c.id, c.name])), ...people }
  const running = stops.filter((s) => !s.finished_at)
  return (
    <>
      <section aria-labelledby="ops-stops">
        <h2 id="ops-stops">Emergency stops</h2>
        <p className="page__hint">A stop leaves a freeze on over its scope until you lift it above.</p>
        {running.map((s) => (
          <LiveStop key={s.id} stop={s} done={reload} />
        ))}
        {stops.length === 0 ? (
          <p className="notice">No emergency stop has been made.</p>
        ) : (
          <ul className="rows" aria-label="Emergency stops" data-tour="ops-stops">
            {stops.map((s) => (
              <li key={s.id} className="rows__split">
                <div className="rows__grow">
                  <div className="rows__title">
                    <span>
                      {stopModes[s.mode].label}: {scopeWords(s, names)}
                    </span>
                  </div>
                  <div className="rows__meta">
                    <span>{when(s.created_at)}</span>
                    <span>{stopProgress(s)}</span>
                    <span>Reason: {s.reason}</span>
                  </div>
                </div>
                <StatusBadge tone={s.finished_at ? (s.failed ? 'danger' : 'neutral') : 'running'}>{s.finished_at ? (s.failed ? 'Finished with failures' : 'Finished') : 'Running'}</StatusBadge>
                {s.mode === 'network_cut' && s.finished_at && <RestoreNetwork stop={s} done={reload} />}
              </li>
            ))}
          </ul>
        )}
      </section>
      <section aria-labelledby="ops-new-stop">
        <h2 id="ops-new-stop">Emergency stop</h2>
        <NewStop defaultMode={defaultMode} choices={choices} people={people} setPeople={setPeople} done={reload} />
      </section>
    </>
  )
}

/** A stop under way, asked again every two seconds until every igloo has an outcome. */
function LiveStop({ stop, done }: { stop: EmergencyStop; done: () => void }) {
  const [now, setNow] = useState(stop)
  useEffect(() => {
    let live = true
    const timer = window.setInterval(() => {
      getJSON<EmergencyStop>(`/api/admin/emergency-stop/${stop.id}`).then(
        (got) => {
          if (!live) return
          setNow(got)
          if (got.finished_at) done()
        },
        () => undefined,
      )
    }, 2000)
    return () => {
      live = false
      window.clearInterval(timer)
    }
  }, [stop.id, done])
  const total = now.done + now.failed + now.skipped + now.remaining
  const failed = (now.items ?? []).filter((i) => i.status === 'failed')
  return (
    <div className="notice" role="status" data-tour="ops-live-stop">
      <p>
        <strong>{stopModes[now.mode].label} under way.</strong> {stopProgress(now)}.
      </p>
      <progress className="reviews__bar" max={total || 1} value={total - now.remaining} aria-label={`${total - now.remaining} of ${total} igloos reached`} />
      {failed.length > 0 && (
        <ul aria-label="Igloos that failed">
          {failed.map((i) => (
            <li key={i.igloo_id}>
              {i.name}: {i.error}
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}

function RestoreNetwork({ stop, done }: { stop: EmergencyStop; done: () => void }) {
  const [open, setOpen] = useState(false)
  const [reason, setReason] = useState('')
  const [error, setError] = useState('')
  const [kept, setKept] = useState<CutIgloo[]>([])
  if (!open)
    return (
      <>
        <Button variant="secondary" onClick={() => setOpen(true)}>
          Restore network
        </Button>
        {kept.length > 0 && <p role="status">{stillCut(kept)}</p>}
      </>
    )
  const submit = (e: FormEvent) => {
    e.preventDefault()
    sendJSON<{ still_cut: CutIgloo[] }>('POST', `/api/admin/emergency-stop/${stop.id}/restore-network`, { reason: reason.trim() }).then((r) => {
      setKept(r.still_cut)
      setOpen(false)
      setReason('')
      done()
    }, (e) => setError(failure(e)))
  }
  return (
    <form onSubmit={submit} aria-label="Restore network" className="page__form">
      <TextField label="Reason" required maxLength={500} value={reason} error={error || undefined} onChange={(e) => setReason(e.target.value)} />
      <div className="page__actions">
        <Button type="submit" variant="primary">
          Restore network
        </Button>
      </div>
    </form>
  )
}

function NewStop({ defaultMode, choices, people, setPeople, done }: { defaultMode: StopForm['mode']; choices: Choices; people: Record<string, string>; setPeople: (p: Record<string, string>) => void; done: () => void }) {
  const blank: StopForm = { ...emptyStop, mode: defaultMode }
  const [form, setForm] = useState<StopForm>(blank)
  const [preview, setPreview] = useState<Preview>()
  const [confirm, setConfirm] = useState('')
  const [error, setError] = useState<{ field?: string; text: string }>()
  const [found, setFound] = useState<AdminUser[] | null>([])
  const edit = (change: Partial<StopForm>) => {
    setForm((f) => ({ ...f, ...change }))
    setPreview(undefined)
    setConfirm('')
  }
  const fail = (e: unknown) => setError({ field: e instanceof ApiError ? (e.details.field as string | undefined) : undefined, text: failure(e) })
  const review = (e: FormEvent) => {
    e.preventDefault()
    setError(undefined)
    sendJSON<Preview>('POST', '/api/admin/emergency-stop/preview', stopRequest(form)).then(setPreview, fail)
  }
  const stop = () => {
    setError(undefined)
    sendJSON('POST', '/api/admin/emergency-stop', stopRequest(form, confirm)).then(() => {
      setForm(blank)
      setPreview(undefined)
      setConfirm('')
      done()
    }, fail)
  }
  const search = (q: string) => {
    if (q.trim().length < 2) return setFound([])
    getJSON<{ users: AdminUser[] }>(`/api/admin/users?q=${encodeURIComponent(q.trim())}`).then(
      (got) => setFound(got.users),
      () => setFound(null),
    )
  }
  const fieldError = (field: string) => (error?.field === field ? error.text : undefined)
  const options = form.scope === 'groups' ? choices.groups : form.scope === 'templates' ? choices.templates : []
  const toggle = (id: string, on: boolean) => edit({ targets: on ? [...form.targets, id] : form.targets.filter((t) => t !== id) })
  return (
    <form className="page__form" onSubmit={review} aria-label="Emergency stop" data-tour="ops-new-stop">
      <Select label="Scope" value={form.scope} onChange={(e) => edit({ scope: e.target.value as StopForm['scope'], targets: [] })}>
        <option value="all">Every igloo</option>
        {choices.groups.length > 0 && <option value="groups">Chosen groups</option>}
        {choices.templates.length > 0 && <option value="templates">Chosen templates</option>}
        <option value="users">Chosen people</option>
        <option value="tag">A Proxmox tag</option>
      </Select>
      {options.length > 0 && (
        <fieldset className="checks">
          <legend>{form.scope === 'groups' ? 'Groups' : 'Templates'}</legend>
          {options.map((o) => (
            <Checkbox key={o.id} label={o.name} checked={form.targets.includes(o.id)} onChange={(e) => toggle(o.id, e.target.checked)} />
          ))}
        </fieldset>
      )}
      {form.scope === 'users' && (
        <fieldset className="checks">
          <legend>People</legend>
          <TextField label="Find people" help="Part of a name or sign-in name." onChange={(e) => search(e.target.value)} />
          {found === null && <p className="notice">You can’t search people. Ask someone with users.read.</p>}
          {[...form.targets.filter((t) => !(found ?? []).some((u) => u.id === t)).map((id) => ({ id, name: people[id] ?? id })), ...(found ?? []).map((u) => ({ id: u.id, name: u.name }))].map((p) => (
            <Checkbox
              key={p.id}
              label={p.name}
              checked={form.targets.includes(p.id)}
              onChange={(e) => {
                setPeople({ ...people, [p.id]: p.name })
                toggle(p.id, e.target.checked)
              }}
            />
          ))}
        </fieldset>
      )}
      {form.scope === 'tag' && <TextField label="Tag" help="A tag on the containers in Proxmox, such as iglu-gpu." required value={form.tag} error={fieldError('targets')} onChange={(e) => edit({ tag: e.target.value })} />}
      {form.scope !== 'tag' && fieldError('targets') && (
        <p className="notice notice--error" role="alert">
          {fieldError('targets')}
        </p>
      )}
      <Select label="Mode" help={stopModes[form.mode].help} value={form.mode} onChange={(e) => edit({ mode: e.target.value as StopForm['mode'] })}>
        {Object.entries(stopModes).map(([mode, m]) => (
          <option key={mode} value={mode}>
            {m.label}
          </option>
        ))}
      </Select>
      <TextField label="Reason" help="For the audit log." maxLength={500} required value={form.reason} error={fieldError('reason')} onChange={(e) => edit({ reason: e.target.value })} />
      {!preview && (
        <div className="page__actions">
          <Button type="submit" variant="secondary">
            Review the stop
          </Button>
        </div>
      )}
      {preview && (
        <div className="notice notice--error" data-tour="ops-stop-confirm">
          <p>
            This reaches {preview.igloos} {preview.igloos === 1 ? 'igloo' : 'igloos'} of {preview.owners} {preview.owners === 1 ? 'person' : 'people'}, who will each be told. A freeze stays on over the scope until you lift it.
          </p>
          <TextField label={`Type ${preview.confirm} to confirm`} autoComplete="off" spellCheck={false} value={confirm} error={fieldError('confirm')} onChange={(e) => setConfirm(e.target.value)} />
          <div className="page__actions">
            <Button variant="ghost" onClick={() => setPreview(undefined)}>
              Back
            </Button>
            <Button variant="danger" disabled={confirm.trim() !== preview.confirm} onClick={stop}>
              {stopModes[form.mode].label}
            </Button>
          </div>
        </div>
      )}
      {error && !error.field && (
        <p className="notice notice--error" role="alert">
          {error.text}
        </p>
      )}
    </form>
  )
}
