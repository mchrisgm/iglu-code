import { useEffect, useId, useRef, useState, type FormEvent } from 'react'
import { useNavigate } from 'react-router'
import { ApiError, getJSON, sendJSON, type DataCredential, type DataCredentialSource } from '../api/client'
import { Button, Checkbox, Dialog, EmptyState, ErrorState, Skeleton, TextField } from '../components'
import { dateFormat } from '../time'

type State = { status: 'loading' } | { status: 'ready'; sources: DataCredentialSource[] } | { status: 'error'; error: ApiError }

const day = dateFormat({ dateStyle: 'medium' }).format

/** The line under a source: whose sign-in Iglu has, and for how long. */
export function credentialText(c?: DataCredential): string {
  if (!c) return 'No sign-in stored'
  return c.remember ? `Signed in as ${c.username}, saved ${day(new Date(c.updated_at))}` : `Signed in as ${c.username} until you sign out of Iglu`
}

/** Profile → Data credentials (spec §8.2): the person's own sign-in for sources that take one. */
export function DataCredentials() {
  const navigate = useNavigate()
  const [state, setState] = useState<State>({ status: 'loading' })
  const [attempt, setAttempt] = useState(0)
  const [editing, setEditing] = useState<DataCredentialSource>()
  const [deleting, setDeleting] = useState<DataCredentialSource>()
  const [done, setDone] = useState('')
  const result = useRef<HTMLParagraphElement>(null)

  useEffect(() => {
    let current = true
    getJSON<{ sources: DataCredentialSource[] }>('/api/me/data-credentials').then(
      ({ sources }) => current && setState({ status: 'ready', sources }),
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
  return (
    <section aria-labelledby="data-credentials-heading" data-tour="profile-data-credentials">
      <h2 id="data-credentials-heading">Data credentials</h2>
      <p className="page__hint">
        Your own sign-in for data sources that need one. It is kept encrypted, never shown again, and reaches your igloos only when you connect.
      </p>
      {done && (
        <p className="notice" role="status" tabIndex={-1} ref={result}>
          {done}
        </p>
      )}
      {state.status === 'loading' && <Skeleton label="Loading your data credentials" />}
      {state.status === 'error' && !signedOut && (
        <ErrorState title="Can’t load your data credentials" onRetry={() => setAttempt((n) => n + 1)}>
          Check your connection and try again.
        </ErrorState>
      )}
      {state.status === 'ready' && state.sources.length === 0 && (
        <EmptyState title="No sources need your own sign-in">Sources you can use sign in for you. If one later needs your own account, set it here.</EmptyState>
      )}
      {state.status === 'ready' && state.sources.length > 0 && (
        <ul className="rows" aria-labelledby="data-credentials-heading" data-tour="data-credentials-list">
          {state.sources.map((s) => (
            <li key={s.slug} className="rows__split">
              <div>
                <div className="rows__title">
                  <span className="rows__wrap">{s.name}</span>
                  <span className={s.environment === 'prod' ? 'env env--prod' : 'env'}>{s.environment.toUpperCase()}</span>
                </div>
                <div className="rows__meta">
                  <span className="rows__wrap">{credentialText(s.credential)}</span>
                </div>
              </div>
              <div className="page__actions">
                <Button onClick={() => setEditing(s)} aria-label={`${s.credential ? 'Change' : 'Set'} your sign-in for ${s.name}`} data-tour="data-credentials-set">
                  {s.credential ? 'Change' : 'Set sign-in'}
                </Button>
                {s.credential && (
                  <Button onClick={() => setDeleting(s)} aria-label={`Delete your sign-in for ${s.name}`} data-tour="data-credentials-delete">
                    Delete
                  </Button>
                )}
              </div>
            </li>
          ))}
        </ul>
      )}
      {editing && <CredentialDialog source={editing} onClose={() => setEditing(undefined)} onSaved={() => finished(`Sign-in for ${editing.name} saved. Your igloos use it the next time you connect.`)} />}
      <DeleteDialog source={deleting} onClose={() => setDeleting(undefined)} onDeleted={(name) => finished(`Sign-in for ${name} deleted.`)} />
    </section>
  )
}

function CredentialDialog({ source, onClose, onSaved }: { source: DataCredentialSource; onClose: () => void; onSaved: () => void }) {
  const navigate = useNavigate()
  const formId = useId()
  const [username, setUsername] = useState(source.credential?.username ?? '')
  const [password, setPassword] = useState('')
  const [remember, setRemember] = useState(source.credential?.remember ?? true)
  const [checked, setChecked] = useState(false)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<ApiError>()
  const field = typeof error?.details.field === 'string' ? error.details.field : ''
  const failed = (name: string) => (field === name ? error?.detail : undefined)
  const userError = (checked && !username.trim() && 'Enter your user name for this source.') || failed('username')
  const passwordError = (checked && !password && 'Enter your password for this source.') || failed('password')

  const submit = (e: FormEvent) => {
    e.preventDefault()
    setChecked(true)
    if (!username.trim() || !password) return
    setSaving(true)
    setError(undefined)
    sendJSON<DataCredential>('PUT', `/api/me/data-credentials/${encodeURIComponent(source.slug)}`, { username: username.trim(), password, remember }).then(onSaved, (err: unknown) => {
      const failure = err instanceof ApiError ? err : new ApiError(0)
      if (failure.status === 401) navigate('/sign-in', { replace: true })
      setSaving(false)
      setError(failure)
    })
  }
  const general = error && !field ? error.detail || 'Unable to save your sign-in. Check your connection and try again.' : undefined
  return (
    <Dialog
      open
      onClose={onClose}
      title={`Your sign-in for ${source.name}`}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button type="submit" form={formId} variant="primary" loading={saving} data-tour="data-credentials-save">
            Save sign-in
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
          label="User name"
          value={username}
          onChange={(e) => setUsername(e.target.value)}
          autoComplete="off"
          spellCheck={false}
          maxLength={256}
          help="Your account on this source, not your Iglu sign-in."
          error={userError || undefined}
          data-tour="data-credentials-username"
        />
        <TextField
          label="Password"
          type="password"
          value={password}
          onChange={(e) => setPassword(e.target.value)}
          autoComplete="new-password"
          maxLength={4096}
          help={source.credential ? 'Enter it again to change anything. Never shown again.' : 'Never shown again, to you or anyone else.'}
          error={passwordError || undefined}
          data-tour="data-credentials-password"
        />
        <Checkbox
          label="Keep it for later sessions"
          checked={remember}
          onChange={(e) => setRemember(e.target.checked)}
          note="Untick to keep it only until you sign out of Iglu."
          data-tour="data-credentials-remember"
        />
      </form>
    </Dialog>
  )
}

function DeleteDialog({ source, onClose, onDeleted }: { source?: DataCredentialSource; onClose: () => void; onDeleted: (name: string) => void }) {
  const [working, setWorking] = useState(false)
  const [failed, setFailed] = useState(false)
  const remove = () => {
    if (!source) return
    setWorking(true)
    setFailed(false)
    sendJSON('DELETE', `/api/me/data-credentials/${encodeURIComponent(source.slug)}`).then(
      () => {
        setWorking(false)
        onDeleted(source.name)
      },
      () => {
        setWorking(false)
        setFailed(true)
      },
    )
  }
  return (
    <Dialog
      open={!!source}
      onClose={onClose}
      title={`Delete your sign-in for ${source?.name ?? 'this source'}`}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="danger" onClick={remove} loading={working} data-tour="data-credentials-confirm-delete">
            Delete sign-in
          </Button>
        </>
      }
    >
      <p>New connections from your igloos stop working until you set it again. Connections already open, and values your igloos cached, last until the igloo stops or for 8 hours at most.</p>
      {failed && (
        <p className="notice notice--error" role="alert">
          Unable to delete your sign-in. Check your connection and try again.
        </p>
      )}
    </Dialog>
  )
}
