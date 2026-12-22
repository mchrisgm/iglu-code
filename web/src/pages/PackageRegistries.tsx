import { useState } from 'react'
import { Link, useLocation, useNavigate, useOutletContext, useParams } from 'react-router'
import { ApiError, getJSON, sendJSON, type CABundle, type Me, type PackageRegistry, type RegistryTest } from '../api/client'
import { Button, Checkbox, Dialog, EmptyState, ErrorState, Select, Skeleton, StatusBadge, TextField } from '../components'
import { idFrom } from './egressSetView'
import { authTypes, bodyOf, draftOf, ecosystems, keptRegistry, type RegistryDraft } from './registryView'
import { stepUp } from './roleDraft'
import './shell.css'
import { StepUp } from './StepUp'
import { useLoad } from './useLoad'
import { ObjectTabs } from './History'
import { Nudge } from './Nudge'
import { dateFormat } from '../time'

const manage = 'catalog.registries.manage'
const ecosystemLabel = (id: string) => ecosystems.find((e) => e.id === id)?.label ?? id
const authLabel = (id: string) => authTypes.find((a) => a.id === id)?.label ?? id
const back = (
  <Link to="/admin/package-registries" className="page__back">
    All package registries
  </Link>
)
const noAccess = <ErrorState title="You don’t have access to package registries">Reading them needs the policies.read permission.</ErrorState>

function Badges({ r }: { r: PackageRegistry }) {
  return (
    <>
      {!r.enabled && <StatusBadge tone="neutral">Disabled</StatusBadge>}
      {r.public_upstream && <StatusBadge tone="info">Public upstream</StatusBadge>}
      {r.trusted_host && <StatusBadge tone="danger">Trusted host</StatusBadge>}
    </>
  )
}

const day = dateFormat({ dateStyle: 'medium' }).format

/** Test connection (spec §9.1): Iglu asks the registry's index, and says what came back. */
function TestConnection({ id }: { id: string }) {
  const [testing, setTesting] = useState(false)
  const [result, setResult] = useState<RegistryTest>()
  const [failed, setFailed] = useState(false)
  const run = () => {
    setTesting(true)
    setFailed(false)
    sendJSON<RegistryTest>('POST', `/api/admin/package-registries/${id}/test`).then(
      (r) => {
        setTesting(false)
        setResult(r)
      },
      () => {
        setTesting(false)
        setResult(undefined)
        setFailed(true)
      },
    )
  }
  return (
    <section className="probe" aria-labelledby="probe-title" data-tour="registry-test">
      <div className="page__section-header">
        <h2 id="probe-title">Connection</h2>
        <Button loading={testing} onClick={run}>
          Test connection
        </Button>
      </div>
      <div role="status">
        {failed && <p className="notice notice--error">Unable to run the test. Check your connection and try again.</p>}
        {result && (
          <>
            <p className="rows__meta">
              {result.reachable ? <StatusBadge tone="info">Reachable</StatusBadge> : <StatusBadge tone="danger">Not reachable</StatusBadge>}
              {result.reachable && <span>HTTP {result.status}</span>}
              <span>{result.latency_ms} ms</span>
            </p>
            {result.status >= 400 && <p className="notice">The registry answered, but not with its index. Check the address and the package manager.</p>}
            <dl className="facts">
              <dt>Asked</dt>
              <dd>
                <code className="rows__wrap">{result.url}</code>
              </dd>
              {result.error && (
                <>
                  <dt>Error</dt>
                  <dd className="rows__wrap">{result.error}</dd>
                </>
              )}
              {result.tls && (
                <>
                  <dt>Certificate</dt>
                  <dd className="rows__wrap">
                    {result.tls.subject}, issued by {result.tls.issuer}, valid until {day(new Date(result.tls.not_after))}
                  </dd>
                  <dt>Trusted</dt>
                  <dd className="rows__wrap">{result.tls.verified ? 'Yes' : `No: ${result.tls.problem}`}</dd>
                  <dt>TLS</dt>
                  <dd>
                    {result.tls.version}, {result.tls.cipher}
                  </dd>
                </>
              )}
            </dl>
          </>
        )}
        {!result && !failed && <p className="page__hint">Iglu asks the registry’s index for a known address, as igloos reach it, without credentials.</p>}
      </div>
    </section>
  )
}

/** Admin → Package registries: the package sources registry profiles point igloos at (spec §9.1). */
export function PackageRegistries() {
  const me = useOutletContext<Me>()
  const loaded = useLoad(() => getJSON<{ registries: PackageRegistry[] }>('/api/admin/package-registries'))
  return (
    <main className="page">
      <div className="page__section-header">
        <h1>Package registries</h1>
        {me.permissions.includes(manage) && (
          <Link to="/admin/package-registries/new" className="btn btn--primary" data-tour="registries-new">
            New registry
          </Link>
        )}
      </div>
      <p className="page__hint">Registry profiles point each package manager in an igloo at these sources. Credentials stay in Key Vault: a registry names the secret, never holds it.</p>
      <Nudge feature="package-registries" tutorial="package-registries" />
      {loaded.status === 'loading' && <Skeleton label="Loading package registries" lines={6} />}
      {loaded.status === 'error' &&
        (loaded.error.status === 403 ? (
          noAccess
        ) : (
          <ErrorState title="Unable to load package registries" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        ))}
      {loaded.status === 'ready' &&
        (loaded.data.registries.length === 0 ? (
          <EmptyState title="No package registries yet">Add your firm’s mirror, such as a Nexus or Artifactory PyPI proxy, so profiles can point igloos at it.</EmptyState>
        ) : (
          <ul className="rows" aria-label="Package registries" data-tour="registries-list">
            {loaded.data.registries.map((r) => (
              <li key={r.id}>
                <div className="rows__title">
                  <Link to={`/admin/package-registries/${r.id}`}>{r.name}</Link>
                  <span className="rows__source">{r.id}</span>
                </div>
                <div className="rows__meta">
                  <span>{ecosystemLabel(r.ecosystem)}</span>
                  <code className="rows__wrap">{r.host}</code>
                  <Badges r={r} />
                </div>
              </li>
            ))}
          </ul>
        ))}
    </main>
  )
}

/** Admin → Package registries → one registry, or a new one. */
export function PackageRegistryPage() {
  const { id = 'new' } = useParams()
  return <RegistryView key={id} id={id} />
}

function RegistryView({ id }: { id: string }) {
  const loaded = useLoad(() =>
    Promise.all([
      id === 'new' ? Promise.resolve(undefined) : getJSON<PackageRegistry>(`/api/admin/package-registries/${id}`),
      getJSON<{ bundles: CABundle[] }>('/api/admin/ca-bundles').then((r) => r.bundles),
    ]),
  )
  if (loaded.status !== 'ready') {
    return (
      <main className="page">
        {back}
        {loaded.status === 'loading' ? (
          <Skeleton label="Loading the registry" lines={8} />
        ) : loaded.error.status === 404 ? (
          <ErrorState title="No such registry">It may have been deleted.</ErrorState>
        ) : loaded.error.status === 403 ? (
          noAccess
        ) : (
          <ErrorState title="Unable to load the registry" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        )}
      </main>
    )
  }
  return <RegistryEditor registry={loaded.data[0]} bundles={loaded.data[1]} onSaved={loaded.retry} />
}

function RegistryEditor({ registry, bundles, onSaved }: { registry?: PackageRegistry; bundles: CABundle[]; onSaved: () => void }) {
  const me = useOutletContext<Me>()
  const navigate = useNavigate()
  const { pathname } = useLocation()
  const [kept] = useState(() => keptRegistry(stepUp.take(sessionStorage, pathname)))
  const canEdit = me.permissions.includes(manage)
  const [draft, setDraft] = useState<RegistryDraft | undefined>(() => kept ?? (registry ? undefined : draftOf(undefined)))
  const [idTouched, setIdTouched] = useState(false)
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
    const request = registry
      ? sendJSON<PackageRegistry>('PUT', `/api/admin/package-registries/${registry.id}`, { ...bodyOf(draft), version: registry.version })
      : sendJSON<PackageRegistry>('POST', '/api/admin/package-registries', { ...bodyOf(draft), id: draft.id })
    request.then(
      (saved) => {
        setSaving(false)
        if (!registry) return navigate(`/admin/package-registries/${saved.id}`, { replace: true })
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
    if (!registry) return
    setSaving(true)
    sendJSON('DELETE', `/api/admin/package-registries/${registry.id}`).then(
      () => navigate('/admin/package-registries'),
      (e: unknown) => {
        setSaving(false)
        setDeleting(false)
        refused(e)
      },
    )
  }
  const field = typeof error?.details.field === 'string' ? error.details.field : ''
  const edit = (patch: Partial<RegistryDraft>) => {
    if (draft) setDraft({ ...draft, ...patch })
    if (field && field in patch) setError(undefined)
  }
  const failed = (name: string) => (field === name ? error?.detail : undefined)
  return (
    <main className="page">
      {back}
      <div className="page__section-header">
        <h1>{registry ? registry.name : 'New registry'}</h1>
        {registry && !draft && canEdit && (
          <div className="settings__actions">
            <Button onClick={() => setDeleting(true)}>Delete</Button>
            <Button variant="primary" onClick={() => setDraft(draftOf(registry))} data-tour="registry-edit">
              Edit
            </Button>
          </div>
        )}
      </div>
      {registry && <ObjectTabs kind="package_registry" id={registry.id} current="details" />}
      {kept && <p className="notice" role="status">You’re signed in again. Your changes are back: check them and save.</p>}
      {draft ? (
        <div className="page__form" data-tour="registry-form">
          <TextField
            label="Name"
            value={draft.name}
            maxLength={100}
            onChange={(e) => edit({ name: e.target.value, id: registry || idTouched ? draft.id : idFrom(e.target.value) })}
            error={failed('name')}
            required
          />
          {!registry && (
            <TextField
              label="ID"
              value={draft.id}
              maxLength={64}
              spellCheck={false}
              help="Profiles name the registry by it. It can’t be changed later."
              onChange={(e) => {
                setIdTouched(true)
                edit({ id: e.target.value })
              }}
              error={failed('id')}
              required
            />
          )}
          <Select label="Package manager" value={draft.ecosystem} onChange={(e) => edit({ ecosystem: e.target.value as RegistryDraft['ecosystem'] })} error={failed('ecosystem')} data-tour="registry-ecosystem">
            {ecosystems.map((e) => (
              <option key={e.id} value={e.id}>
                {e.label}
              </option>
            ))}
          </Select>
          <TextField
            label="Address"
            type="url"
            value={draft.url}
            maxLength={2000}
            spellCheck={false}
            placeholder="https://nexus.firm.example/repository/pypi/simple/"
            help="The index address, without credentials. https, or http for a trusted host."
            onChange={(e) => edit({ url: e.target.value })}
            error={failed('url')}
            required
          />
          <Select label="Credentials" value={draft.auth} onChange={(e) => edit({ auth: e.target.value as RegistryDraft['auth'] })} error={failed('auth')}>
            {authTypes.map((a) => (
              <option key={a.id} value={a.id}>
                {a.label}
              </option>
            ))}
          </Select>
          {draft.auth !== 'none' && (
            <TextField
              label="Key Vault secret"
              value={draft.secret_name}
              maxLength={127}
              spellCheck={false}
              help="The name of the secret that holds the credentials. Iglu fetches it when an igloo starts and never stores it."
              onChange={(e) => edit({ secret_name: e.target.value })}
              error={failed('secret_name')}
              required
              data-tour="registry-secret"
            />
          )}
          <Select
            label="CA bundle"
            value={draft.ca_bundle}
            onChange={(e) => edit({ ca_bundle: e.target.value })}
            error={failed('ca_bundle')}
            help={bundles.length === 0 ? 'No CA bundles yet. Add one under CA bundles if a private CA signs this registry.' : 'For a registry whose certificate your firm’s own CA signed. Igloos using it trust the bundle.'}
            data-tour="registry-ca-bundle"
          >
            <option value="">None: a public CA signs it</option>
            {bundles.map((b) => (
              <option key={b.id} value={b.id}>
                {b.name}
              </option>
            ))}
          </Select>
          <Checkbox label="Trusted host" note="Allows plain http and tells tools to skip certificate checks for this host. Only for internal registries." checked={draft.trusted_host} onChange={(e) => edit({ trusted_host: e.target.checked })} />
          <Checkbox label="Public upstream" note="This is a public registry, such as pypi.org. Igloos reach it only where policies allow public registries." checked={draft.public_upstream} onChange={(e) => edit({ public_upstream: e.target.checked })} />
          <Checkbox label="Enabled" note="A disabled registry is left out of every igloo’s files and allowlist." checked={draft.enabled} onChange={(e) => edit({ enabled: e.target.checked })} />
          <TextField label="Notes" value={draft.notes} maxLength={2000} help="Optional. Who runs it, or what it mirrors." onChange={(e) => edit({ notes: e.target.value })} error={failed('notes')} />
        </div>
      ) : (
        registry && (
          <>
            <p className="rows__meta">
              <span className="rows__source">{registry.id}</span>
              <span>Version {registry.version}</span>
              <Badges r={registry} />
            </p>
            <dl className="facts" data-tour="registry-facts">
              <dt>Package manager</dt>
              <dd>{ecosystemLabel(registry.ecosystem)}</dd>
              <dt>Address</dt>
              <dd>
                <code className="rows__wrap">{registry.url}</code>
              </dd>
              <dt>Credentials</dt>
              <dd>{registry.auth === 'none' ? 'None' : `${authLabel(registry.auth)}, from the Key Vault secret ${registry.secret_name}`}</dd>
              <dt>CA bundle</dt>
              <dd>{registry.ca_bundle ? <Link to={`/admin/ca-bundles/${registry.ca_bundle}`}>{bundles.find((b) => b.id === registry.ca_bundle)?.name ?? registry.ca_bundle}</Link> : 'None'}</dd>
              {registry.notes && (
                <>
                  <dt>Notes</dt>
                  <dd>{registry.notes}</dd>
                </>
              )}
            </dl>
            {canEdit && <TestConnection id={registry.id} />}
          </>
        )
      )}
      {error && !field && (
        <p className="notice notice--error" role="alert">
          {error.detail || 'Unable to save. Check your connection and try again.'}
        </p>
      )}
      {draft && (
        <div className="savebar" role="region" aria-label="Unsaved registry">
          <span>{registry ? 'Unsaved changes' : 'New registry, not saved'}</span>
          <Button onClick={() => (registry ? (setDraft(undefined), setError(undefined)) : navigate('/admin/package-registries'))}>{registry ? 'Discard' : 'Cancel'}</Button>
          <Button variant="primary" loading={saving} onClick={save} data-tour="registry-save">
            {registry ? 'Save registry' : 'Create registry'}
          </Button>
        </div>
      )}
      {deleting && registry && (
        <Dialog
          open
          onClose={() => setDeleting(false)}
          title={`Delete ${registry.name}`}
          footer={
            <>
              <Button onClick={() => setDeleting(false)}>Cancel</Button>
              <Button variant="danger" loading={saving} onClick={remove}>
                Delete registry
              </Button>
            </>
          }
        >
          <p>Iglu refuses while a registry profile uses it. This cannot be undone.</p>
        </Dialog>
      )}
      <StepUp open={askSignIn} onClose={() => setAskSignIn(false)} draft={draft} />
    </main>
  )
}
