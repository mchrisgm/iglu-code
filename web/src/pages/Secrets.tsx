import { useId, useState } from 'react'
import { Link, useLocation, useNavigate, useOutletContext, useParams } from 'react-router'
import { ApiError, getJSON, sendJSON, type CatalogSecret, type Me } from '../api/client'
import { Button, Dialog, EmptyState, ErrorState, Icon, Select, Skeleton, StatusBadge, TextField } from '../components'
import { idFrom } from './egressSetView'
import { ObjectTabs } from './History'
import { PersonPicker } from './PersonPicker'
import { stepUp } from './roleDraft'
import { bodyOf, classifications, draftOf, envVarFrom, keptSecret, type SecretDraft } from './secretView'
import './shell.css'
import { StepUp } from './StepUp'
import { useLoad } from './useLoad'

const manage = 'catalog.secrets.manage'
const back = (
  <Link to="/admin/secrets" className="page__back">
    All secrets
  </Link>
)
const noAccess = <ErrorState title="You don’t have access to the secrets catalogue">Reading it needs the policies.read permission.</ErrorState>

function Classification({ value }: { value: CatalogSecret['classification'] }) {
  const c = classifications.find((c) => c.value === value) ?? classifications[1]
  return <StatusBadge tone={c.tone}>{c.label}</StatusBadge>
}

/** Admin → Secrets: the Key Vault secrets igloos may get, by name only (spec §12.10). */
export function Secrets() {
  const me = useOutletContext<Me>()
  const loaded = useLoad(() => getJSON<{ secrets: CatalogSecret[] }>('/api/admin/secrets'))
  return (
    <main className="page">
      <div className="page__section-header">
        <h1>Secrets</h1>
        {me.permissions.includes(manage) && (
          <Link to="/admin/secrets/new" className="btn btn--primary" data-tour="secrets-new">
            New secret
          </Link>
        )}
      </div>
      <p className="page__hint">Each entry names a Key Vault secret and the variable igloos get it under. Policies grant entries by name or pattern. Iglu never stores or shows a value: it reads the vault when an igloo starts.</p>
      {loaded.status === 'loading' && <Skeleton label="Loading secrets" lines={6} />}
      {loaded.status === 'error' &&
        (loaded.error.status === 403 ? (
          noAccess
        ) : (
          <ErrorState title="Unable to load secrets" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        ))}
      {loaded.status === 'ready' &&
        (loaded.data.secrets.length === 0 ? (
          <EmptyState title="No secrets yet">Add the Key Vault secrets igloos may use, then grant them in a policy’s secret names.</EmptyState>
        ) : (
          <ul className="rows" aria-label="Secrets" data-tour="secrets-list">
            {loaded.data.secrets.map((s) => (
              <li key={s.id}>
                <div className="rows__title">
                  <Link to={`/admin/secrets/${s.id}`}>{s.name}</Link>
                  <span className="rows__source">{s.id}</span>
                </div>
                <div className="rows__meta">
                  <code>{s.env_var}</code>
                  <Classification value={s.classification} />
                  <span>{s.owner_name ? `Owner ${s.owner_name}` : 'No owner'}</span>
                </div>
              </li>
            ))}
          </ul>
        ))}
    </main>
  )
}

/** Admin → Secrets → one entry, or a new one. */
export function SecretPage() {
  const { id = 'new' } = useParams()
  return <SecretView key={id} id={id} />
}

function SecretView({ id }: { id: string }) {
  const loaded = useLoad(() => (id === 'new' ? Promise.resolve(undefined) : getJSON<CatalogSecret>(`/api/admin/secrets/${id}`)))
  if (loaded.status !== 'ready') {
    return (
      <main className="page">
        {back}
        {loaded.status === 'loading' ? (
          <Skeleton label="Loading the secret" lines={8} />
        ) : loaded.error.status === 404 ? (
          <ErrorState title="No such secret">It may have been deleted.</ErrorState>
        ) : loaded.error.status === 403 ? (
          noAccess
        ) : (
          <ErrorState title="Unable to load the secret" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        )}
      </main>
    )
  }
  return <SecretEditor secret={loaded.data} onSaved={loaded.retry} />
}

function SecretEditor({ secret, onSaved }: { secret?: CatalogSecret; onSaved: () => void }) {
  const me = useOutletContext<Me>()
  const navigate = useNavigate()
  const { pathname } = useLocation()
  const descriptionId = useId()
  const [kept] = useState(() => keptSecret(stepUp.take(sessionStorage, pathname)))
  const canEdit = me.permissions.includes(manage)
  const [draft, setDraft] = useState<SecretDraft | undefined>(() => kept ?? (secret ? undefined : draftOf(undefined)))
  const [touched, setTouched] = useState({ id: false, env_var: false })
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<ApiError>()
  const [askSignIn, setAskSignIn] = useState(false)
  const [deleting, setDeleting] = useState(false)
  const refused = (e: unknown) => {
    const failure = e instanceof ApiError ? e : new ApiError(0)
    if (failure.code === 'step_up_required') setAskSignIn(true)
    else setError(failure)
  }
  const save = () => {
    if (!draft) return
    setSaving(true)
    setError(undefined)
    const request = secret
      ? sendJSON<CatalogSecret>('PUT', `/api/admin/secrets/${secret.id}`, { ...bodyOf(draft), version: secret.version })
      : sendJSON<CatalogSecret>('POST', '/api/admin/secrets', { ...bodyOf(draft), id: draft.id })
    request.then(
      (saved) => {
        setSaving(false)
        if (!secret) return navigate(`/admin/secrets/${saved.id}`, { replace: true })
        setDraft(undefined)
        onSaved()
      },
      (e: unknown) => {
        setSaving(false)
        refused(e)
      },
    )
  }
  const remove = () => {
    if (!secret) return
    setSaving(true)
    sendJSON('DELETE', `/api/admin/secrets/${secret.id}`).then(
      () => navigate('/admin/secrets'),
      (e: unknown) => {
        setSaving(false)
        setDeleting(false)
        refused(e)
      },
    )
  }
  // 409 id_taken, name_taken or env_var_taken name their field by code.
  const taken = error?.code?.endsWith('_taken') ? error.code.slice(0, -'_taken'.length) : ''
  const field = typeof error?.details.field === 'string' ? error.details.field : taken
  const edit = (patch: Partial<SecretDraft>) => {
    if (draft) setDraft({ ...draft, ...patch })
    if (field && field in patch) setError(undefined)
  }
  const failed = (name: string) => (field === name ? error?.detail : undefined)
  const descriptionError = failed('description')
  return (
    <main className="page">
      {back}
      <div className="page__section-header">
        <h1>{secret ? secret.name : 'New secret'}</h1>
        {secret && !draft && canEdit && (
          <div className="settings__actions">
            <Button onClick={() => setDeleting(true)}>Delete</Button>
            <Button variant="primary" onClick={() => setDraft(draftOf(secret))} data-tour="secret-edit">
              Edit
            </Button>
          </div>
        )}
      </div>
      {secret && <ObjectTabs kind="secret" id={secret.id} current="details" />}
      {kept && <p className="notice" role="status">You’re signed in again. Your changes are back: check them and save.</p>}
      {draft ? (
        <div className="page__form" data-tour="secret-form">
          <TextField
            label="Name"
            value={draft.name}
            maxLength={100}
            help="People see it, with the description, when they choose secrets for an igloo."
            onChange={(e) => {
              const name = e.target.value
              edit({ name, id: secret || touched.id ? draft.id : idFrom(name), env_var: secret || touched.env_var ? draft.env_var : envVarFrom(name) })
            }}
            error={failed('name')}
            required
          />
          {!secret && (
            <TextField
              label="ID"
              value={draft.id}
              maxLength={64}
              spellCheck={false}
              help="Policies and audit name the entry by it. It can’t be changed later."
              onChange={(e) => {
                setTouched({ ...touched, id: true })
                edit({ id: e.target.value })
              }}
              error={failed('id')}
              required
            />
          )}
          <div className="field">
            <label className="field__label" htmlFor={descriptionId}>
              Description
            </label>
            <textarea
              id={descriptionId}
              className="field__input field__input--area"
              rows={3}
              value={draft.description}
              onChange={(e) => edit({ description: e.target.value })}
              aria-describedby={`${descriptionId}-note`}
              aria-invalid={descriptionError ? true : undefined}
              maxLength={2000}
            />
            {descriptionError ? (
              <p id={`${descriptionId}-note`} className="field__error">
                <Icon name="alert" />
                {descriptionError}
              </p>
            ) : (
              <p id={`${descriptionId}-note`} className="field__help">
                Optional. What the secret opens, so people pick the right one.
              </p>
            )}
          </div>
          <TextField
            label="Key Vault secret"
            value={draft.keyvault_secret_name}
            maxLength={127}
            spellCheck={false}
            placeholder="market-data-key"
            help="The secret’s name in the vault: letters, digits and dashes."
            onChange={(e) => edit({ keyvault_secret_name: e.target.value })}
            error={failed('keyvault_secret_name')}
            required
          />
          <TextField
            label="Variable"
            value={draft.env_var}
            maxLength={64}
            spellCheck={false}
            placeholder="MARKET_DATA_KEY"
            help="Igloos get the value under this environment variable: capitals, digits and underscores."
            onChange={(e) => {
              setTouched({ ...touched, env_var: true })
              edit({ env_var: e.target.value })
            }}
            error={failed('env_var')}
            required
          />
          <PersonPicker label="Owner" none="Nobody" value={draft.owner} currentName={draft.owner_name} error={failed('owner')} onChange={(owner, owner_name) => edit({ owner, owner_name })} />
          <Select label="Classification" value={draft.classification} onChange={(e) => edit({ classification: e.target.value as SecretDraft['classification'] })} error={failed('classification')}>
            {classifications.map((c) => (
              <option key={c.value} value={c.value}>
                {c.label}
              </option>
            ))}
          </Select>
        </div>
      ) : (
        secret && (
          <>
            <p className="rows__meta">
              <span className="rows__source">{secret.id}</span>
              <span>Version {secret.version}</span>
              <Classification value={secret.classification} />
            </p>
            <dl className="facts" data-tour="secret-facts">
              <dt>Key Vault secret</dt>
              <dd>
                <code className="rows__wrap">{secret.keyvault_secret_name}</code>
              </dd>
              <dt>Variable</dt>
              <dd>
                <code>{secret.env_var}</code>
              </dd>
              <dt>Owner</dt>
              <dd>{secret.owner_name || 'Nobody'}</dd>
              {secret.description && (
                <>
                  <dt>Description</dt>
                  <dd>{secret.description}</dd>
                </>
              )}
            </dl>
          </>
        )
      )}
      {error && !field && (
        <p className="notice notice--error" role="alert">
          {error.detail || 'Unable to save. Check your connection and try again.'}
        </p>
      )}
      {draft && (
        <div className="savebar" role="region" aria-label="Unsaved secret">
          <span>{secret ? 'Unsaved changes' : 'New secret, not saved'}</span>
          <Button onClick={() => (secret ? (setDraft(undefined), setError(undefined)) : navigate('/admin/secrets'))}>{secret ? 'Discard' : 'Cancel'}</Button>
          <Button variant="primary" loading={saving} onClick={save} data-tour="secret-save">
            {secret ? 'Save secret' : 'Create secret'}
          </Button>
        </div>
      )}
      {deleting && secret && (
        <Dialog
          open
          onClose={() => setDeleting(false)}
          title={`Delete ${secret.name}`}
          footer={
            <>
              <Button onClick={() => setDeleting(false)}>Cancel</Button>
              <Button variant="danger" loading={saving} onClick={remove}>
                Delete secret
              </Button>
            </>
          }
        >
          <p>Igloos stop getting {secret.env_var} the next time their secrets are delivered. A policy that names this secret then matches nothing. The Key Vault secret itself stays. This cannot be undone.</p>
        </Dialog>
      )}
      <StepUp open={askSignIn} onClose={() => setAskSignIn(false)} draft={draft} />
    </main>
  )
}
