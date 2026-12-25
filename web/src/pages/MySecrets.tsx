import { useEffect, useId, useRef, useState, type FormEvent } from 'react'
import { useNavigate } from 'react-router'
import { ApiError, getJSON, sendJSON, type PersonalSecret } from '../api/client'
import { Button, Checkbox, Dialog, EmptyState, ErrorState, Icon, Skeleton, StatusBadge, TextField } from '../components'
import type { Igloo } from './iglooView'
import { bodyOf, deliveryText, draftOf, expiry, filePath, nameProblem, scopeText, type SecretDraft } from './mySecretView'
import { dateFormat, dayOf } from '../time'

type Loaded = { secrets: PersonalSecret[]; allowed: boolean; max: number; igloos: Igloo[] }
type State = { status: 'loading' } | { status: 'ready'; data: Loaded } | { status: 'error'; error: ApiError }

const day = dateFormat({ dateStyle: 'medium' }).format
const reach = 'Your igloos get it at their next start, or when you press Refresh secrets on one.'

/** Profile → My secrets (spec §12.10): the person's own values, such as a personal API key. */
export function MySecrets() {
  const navigate = useNavigate()
  const [state, setState] = useState<State>({ status: 'loading' })
  const [attempt, setAttempt] = useState(0)
  const [editing, setEditing] = useState<{ secret?: PersonalSecret }>()
  const [deleting, setDeleting] = useState<PersonalSecret>()
  const [done, setDone] = useState('')
  const result = useRef<HTMLParagraphElement>(null)

  useEffect(() => {
    let current = true
    Promise.all([
      getJSON<Omit<Loaded, 'igloos'>>('/api/me/secrets'),
      getJSON<{ igloos: Igloo[] }>('/api/igloos'),
    ]).then(
      ([mine, { igloos }]) => current && setState({ status: 'ready', data: { ...mine, igloos } }),
      (e: unknown) => current && setState({ status: 'error', error: e instanceof ApiError ? e : new ApiError(0) }),
    )
    return () => {
      current = false
    }
  }, [attempt])
  const signedOut = state.status === 'error' && state.error.status === 401
  useEffect(() => {
    if (signedOut) navigate('/sign-in', { replace: true })
  }, [signedOut, navigate])
  useEffect(() => {
    if (done) result.current?.focus()
  }, [done])

  const finished = (message: string) => {
    setEditing(undefined)
    setDeleting(undefined)
    setDone(message)
    setAttempt((n) => n + 1)
  }
  const data = state.status === 'ready' ? state.data : undefined
  const full = !!data && data.secrets.length >= data.max
  return (
    <section aria-labelledby="secrets-heading" data-tour="profile-my-secrets">
      <div className="page__section-header">
        <h2 id="secrets-heading">My secrets</h2>
        {data?.allowed && (
          <Button variant="primary" icon="plus" onClick={() => setEditing({})} disabled={full} data-tour="my-secrets-new">
            New secret
          </Button>
        )}
      </div>
      <p className="page__hint">
        Your own values, such as a personal API key, kept encrypted and never shown again. They reach only your igloos, and nobody can read them in a
        snapshot or a template.
      </p>
      {done && (
        <p className="notice" role="status" tabIndex={-1} ref={result}>
          {done}
        </p>
      )}
      {state.status === 'loading' && <Skeleton label="Loading your secrets" />}
      {state.status === 'error' && !signedOut && (
        <ErrorState title="Can’t load your secrets" onRetry={() => setAttempt((n) => n + 1)}>
          Check your connection and try again.
        </ErrorState>
      )}
      {data && !data.allowed && (
        <p className="notice" data-tour="my-secrets-locked">
          <Icon name="lock" /> Your access doesn’t include personal secrets. An admin can grant them through a policy with secrets.personal.
        </p>
      )}
      {data?.allowed && data.secrets.length === 0 && (
        <EmptyState title="No secrets yet">Add a value your code needs, such as an API key. It arrives as an environment variable or a file in your igloos.</EmptyState>
      )}
      {data && data.secrets.length > 0 && (
        <>
          <ul className="rows" aria-labelledby="secrets-heading" data-tour="my-secrets-list">
            {data.secrets.map((s) => (
              <SecretRow key={s.id} secret={s} igloos={data.igloos} onChange={() => setEditing({ secret: s })} onDelete={() => setDeleting(s)} />
            ))}
          </ul>
          {data.allowed && (
            <p className="page__hint">
              {data.secrets.length} of {data.max} secrets used.{full && ' Delete one to add another.'}
            </p>
          )}
        </>
      )}
      {editing && data && (
        <SecretDialog
          secret={editing.secret}
          igloos={data.igloos}
          onClose={() => setEditing(undefined)}
          onSaved={(saved) => finished(editing.secret ? `${saved.name} saved. ${reach}` : `${saved.name} added. ${reach}`)}
        />
      )}
      <DeleteDialog secret={deleting} onClose={() => setDeleting(undefined)} onDeleted={(name) => finished(`${name} deleted. Your igloos lose it within a few minutes.`)} />
    </section>
  )
}

function SecretRow({ secret, igloos, onChange, onDelete }: { secret: PersonalSecret; igloos: Igloo[]; onChange: () => void; onDelete: () => void }) {
  const state = expiry(secret)
  return (
    <li className="rows__split">
      <div>
        <div className="rows__title">
          <code className="rows__wrap">{secret.name}</code>
          {state === 'expired' && <StatusBadge tone="danger">Expired</StatusBadge>}
          {state === 'soon' && <StatusBadge tone="info">Expires soon</StatusBadge>}
        </div>
        {secret.description && <p className="rows__wrap">{secret.description}</p>}
        <div className="rows__meta">
          <span className="rows__wrap">{deliveryText(secret, igloos)}</span>
          <span className="rows__wrap">{scopeText(secret, igloos)}</span>
          {secret.expires_at && <span>{state === 'expired' ? 'Expired' : 'Expires'} {day(new Date(secret.expires_at))}</span>}
          <span>Value set {day(new Date(secret.rotated_at))}</span>
        </div>
      </div>
      <div className="page__actions">
        <Button onClick={onChange} aria-label={`Change ${secret.name}`} data-tour="my-secrets-change">
          Change
        </Button>
        <Button onClick={onDelete} aria-label={`Delete ${secret.name}`} data-tour="my-secrets-delete">
          Delete
        </Button>
      </div>
    </li>
  )
}

function SecretDialog({ secret, igloos, onClose, onSaved }: { secret?: PersonalSecret; igloos: Igloo[]; onClose: () => void; onSaved: (s: PersonalSecret) => void }) {
  const navigate = useNavigate()
  const formId = useId()
  const [draft, setDraft] = useState<SecretDraft>(() => draftOf(secret))
  const [checked, setChecked] = useState(false)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<ApiError>()
  const edit = (patch: Partial<SecretDraft>) => {
    setDraft({ ...draft, ...patch })
    if (typeof error?.details.field === 'string' && error.details.field in patch) setError(undefined)
  }
  const field = typeof error?.details.field === 'string' ? error.details.field : ''
  const failed = (name: string) => (field === name ? error?.detail : undefined)
  const nameError = (!secret && checked && nameProblem(draft.name)) || failed('name')
  const valueError = (!secret && checked && !draft.value && 'Enter the secret’s value.') || failed('value')
  const scopeError = (checked && !draft.everywhere && draft.igloos.length === 0 && 'Choose at least one igloo, or all your igloos.') || failed('igloos')
  const tomorrow = new Date(Date.now() + 86_400_000)

  const submit = (e: FormEvent) => {
    e.preventDefault()
    setChecked(true)
    if ((!secret && (nameProblem(draft.name) || !draft.value)) || (!draft.everywhere && draft.igloos.length === 0)) return
    setSaving(true)
    setError(undefined)
    const request = secret ? sendJSON<PersonalSecret>('PUT', `/api/me/secrets/${secret.id}`, bodyOf(draft)) : sendJSON<PersonalSecret>('POST', '/api/me/secrets', bodyOf(draft))
    request.then(onSaved, (err: unknown) => {
      const failure = err instanceof ApiError ? err : new ApiError(0)
      if (failure.status === 401) navigate('/sign-in', { replace: true })
      setSaving(false)
      setError(failure)
    })
  }
  // Problems the form can't place beside a field: too many secrets, no longer allowed, or no connection.
  const general = error && !field ? error.detail || 'Unable to save the secret. Check your connection and try again.' : undefined
  const name = draft.name.trim().toUpperCase() || 'NAME'
  return (
    <Dialog
      open
      size="large"
      onClose={onClose}
      title={secret ? `Change ${secret.name}` : 'New secret'}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button type="submit" form={formId} variant="primary" loading={saving} data-tour="my-secrets-save">
            {secret ? 'Save changes' : 'Add secret'}
          </Button>
        </>
      }
    >
      <form id={formId} className="page__form" onSubmit={submit} noValidate>
        {general && (
          <p className="notice notice--error" role="alert">
            {general}
          </p>
        )}
        <TextField
          label="Name"
          value={draft.name}
          onChange={(e) => edit({ name: e.target.value })}
          disabled={!!secret}
          autoComplete="off"
          spellCheck={false}
          placeholder="MY_API_KEY"
          help={secret ? 'A secret keeps its name. To rename it, add a new one and delete this.' : 'Capital letters, digits and underscores. It names the variable or file.'}
          error={nameError || undefined}
          data-tour="my-secrets-name"
        />
        <TextField
          label={secret ? 'New value' : 'Value'}
          type="password"
          value={draft.value}
          onChange={(e) => edit({ value: e.target.value })}
          autoComplete="new-password"
          spellCheck={false}
          help={secret ? 'Leave empty to keep the current value. A new value replaces it everywhere.' : 'Never shown again, to you or anyone else.'}
          error={valueError || undefined}
          data-tour="my-secrets-value"
        />
        <TextField label="Description" value={draft.description} onChange={(e) => edit({ description: e.target.value })} maxLength={500} help="Optional. What it is for." error={failed('description')} />
        <fieldset className="checks" data-tour="my-secrets-delivery">
          <legend>Deliver it as</legend>
          <Radio name={`${formId}-delivery`} checked={draft.delivery === 'env'} onChange={() => edit({ delivery: 'env' })} label="An environment variable" note={`New terminals get $${name}.`} />
          <Radio name={`${formId}-delivery`} checked={draft.delivery === 'file'} onChange={() => edit({ delivery: 'file' })} label="A file" note={`${filePath(name, igloos)}, readable only by you.`} />
        </fieldset>
        <fieldset className="checks" aria-describedby={scopeError ? `${formId}-scope-error` : undefined} data-tour="my-secrets-scope">
          <legend>Igloos that get it</legend>
          {scopeError && (
            <p id={`${formId}-scope-error`} className="field__error">
              <Icon name="alert" />
              {scopeError}
            </p>
          )}
          <Radio name={`${formId}-scope`} checked={draft.everywhere} onChange={() => edit({ everywhere: true })} label="All my igloos" note="Including igloos you create later." />
          <Radio name={`${formId}-scope`} checked={!draft.everywhere} onChange={() => edit({ everywhere: false, igloos: draft.igloos })} label="Chosen igloos" note={igloos.length ? 'Only the ones you tick below.' : 'You have no igloos yet.'} />
          {!draft.everywhere &&
            igloos.map((i) => (
              <Checkbox
                key={i.id}
                label={i.name}
                checked={draft.igloos.includes(i.id)}
                onChange={(e) => edit({ igloos: e.target.checked ? [...draft.igloos, i.id] : draft.igloos.filter((id) => id !== i.id) })}
              />
            ))}
        </fieldset>
        <TextField
          label="Expires on"
          type="date"
          value={draft.expires}
          min={dayOf(tomorrow)}
          onChange={(e) => edit({ expires: e.target.value })}
          help="Optional. We remind you 7 days and 1 day before. After that day your igloos stop getting it."
          error={failed('expires_at')}
          data-tour="my-secrets-expires"
        />
      </form>
    </Dialog>
  )
}

function Radio({ name, checked, onChange, label, note }: { name: string; checked: boolean; onChange: () => void; label: string; note: string }) {
  const id = useId()
  return (
    <div className="check">
      <input id={id} type="radio" className="check__box" name={name} checked={checked} onChange={onChange} aria-describedby={`${id}-note`} />
      <label className="check__label" htmlFor={id}>
        {label}
      </label>
      <p id={`${id}-note`} className="check__note">
        {note}
      </p>
    </div>
  )
}

function DeleteDialog({ secret, onClose, onDeleted }: { secret?: PersonalSecret; onClose: () => void; onDeleted: (name: string) => void }) {
  const [working, setWorking] = useState(false)
  const [failed, setFailed] = useState(false)
  const remove = () => {
    if (!secret) return
    setWorking(true)
    setFailed(false)
    sendJSON('DELETE', `/api/me/secrets/${secret.id}`).then(
      () => {
        setWorking(false)
        onDeleted(secret.name)
      },
      () => {
        setWorking(false)
        setFailed(true)
      },
    )
  }
  return (
    <Dialog
      open={!!secret}
      onClose={onClose}
      title={`Delete ${secret?.name ?? 'secret'}`}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="danger" onClick={remove} loading={working} data-tour="my-secrets-confirm-delete">
            Delete secret
          </Button>
        </>
      }
    >
      <p>Your igloos lose it within a few minutes, and Iglu keeps no copy of the value.</p>
      {failed && (
        <p className="notice notice--error" role="alert">
          Unable to delete the secret. Check your connection and try again.
        </p>
      )}
    </Dialog>
  )
}
