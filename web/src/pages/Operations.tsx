import { useState, type FormEvent } from 'react'
import { ApiError, getJSON, sendJSON, type Group, type TemplateVersion } from '../api/client'
import { Button, Checkbox, ErrorState, Select, Skeleton, StatusBadge, TextField } from '../components'
import { emptyFreeze, freezeRequest, type Freeze, type FreezeForm } from './operationsView'
import './shell.css'
import { useLoad } from './useLoad'

const shortTime = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' }).format
const when = (at: string) => <time dateTime={at}>{shortTime(new Date(at))}</time>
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
      (t) => [...new Map(t.templates.map((v) => [v.id, { id: v.id, name: v.name }])).values()],
      () => [],
    ),
  ]).then(([groups, templates]) => ({ groups, templates }))

/** Admin → Operations: freezes now, and the emergency stop (spec §15.1). */
export function Operations() {
  const loaded = useLoad(() => Promise.all([getJSON<{ freezes: Freeze[] }>('/api/admin/freezes'), choices()]))
  return (
    <main className="page">
      <h1>Operations</h1>
      <p className="page__hint">Controls for maintenance and emergencies. Everything here is audited.</p>
      {loaded.status === 'loading' && <Skeleton label="Loading operations" lines={6} />}
      {loaded.status === 'error' &&
        (loaded.error.status === 403 ? (
          <ErrorState title="You don’t have access to operations">{loaded.error.detail || 'Freezing needs the ops.freeze permission.'}</ErrorState>
        ) : (
          <ErrorState title="Unable to load operations" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        ))}
      {loaded.status === 'ready' && <Freezes freezes={loaded.data[0].freezes} choices={loaded.data[1]} reload={loaded.retry} />}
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
  const lift = () => sendJSON('POST', `/api/admin/freezes/${freeze.id}/lift`).then(done, (e) => setError(failure(e)))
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
  const [error, setError] = useState<{ field?: string; text: string }>()
  const edit = (change: Partial<FreezeForm>) => setForm((f) => ({ ...f, ...change }))
  const submit = (e: FormEvent) => {
    e.preventDefault()
    setError(undefined)
    sendJSON('POST', '/api/admin/freezes', freezeRequest(form)).then(
      () => {
        setForm(emptyFreeze)
        done()
      },
      (e) => setError({ field: e instanceof ApiError ? (e.details.field as string | undefined) : undefined, text: failure(e) }),
    )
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
        <Button type="submit" variant="primary">
          Freeze
        </Button>
      </div>
    </form>
  )
}
