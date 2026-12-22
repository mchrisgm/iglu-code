import { useId, useState } from 'react'
import { Link, useLocation, useNavigate, useOutletContext, useParams } from 'react-router'
import { ApiError, getJSON, sendJSON, type CABundle, type CACertificate, type Me } from '../api/client'
import { Button, Dialog, EmptyState, ErrorState, Icon, Skeleton, StatusBadge, TextField } from '../components'
import { bodyOf, draftOf, expiry, keptBundle, type BundleDraft } from './bundleView'
import { idFrom } from './egressSetView'
import { stepUp } from './roleDraft'
import './shell.css'
import { StepUp } from './StepUp'
import { useLoad } from './useLoad'
import { ObjectTabs } from './History'
import { dateFormat } from '../time'

const manage = 'catalog.registries.manage'
const day = dateFormat({ dateStyle: 'medium' }).format
const back = (
  <Link to="/admin/ca-bundles" className="page__back">
    All CA bundles
  </Link>
)
const noAccess = <ErrorState title="You don’t have access to CA bundles">Reading them needs the policies.read permission.</ErrorState>

/** The badges that need an admin's eye: an expired or ending certificate, or one that is no CA. */
function CertificateBadges({ certs }: { certs: CACertificate[] }) {
  const states = certs.map((c) => expiry(c))
  return (
    <>
      {states.includes('expired') && <StatusBadge tone="danger">Expired</StatusBadge>}
      {!states.includes('expired') && states.includes('soon') && <StatusBadge tone="info">Expires soon</StatusBadge>}
      {certs.some((c) => !c.ca) && <StatusBadge tone="neutral">Not a CA</StatusBadge>}
    </>
  )
}

const count = (n: number) => (n === 1 ? '1 certificate' : `${n} certificates`)

/** Admin → CA bundles: private CAs igloos trust for internal registries (spec §9.1). */
export function CABundles() {
  const me = useOutletContext<Me>()
  const loaded = useLoad(() => getJSON<{ bundles: CABundle[] }>('/api/admin/ca-bundles'))
  return (
    <main className="page">
      <div className="page__section-header">
        <h1>CA bundles</h1>
        {me.permissions.includes(manage) && (
          <Link to="/admin/ca-bundles/new" className="btn btn--primary" data-tour="bundles-new">
            New CA bundle
          </Link>
        )}
      </div>
      <p className="page__hint">A registry signed by your firm’s own CA points at a bundle, and igloos using that registry add the bundle to their trust store. Bundles hold certificates only, never keys.</p>
      {loaded.status === 'loading' && <Skeleton label="Loading CA bundles" lines={6} />}
      {loaded.status === 'error' &&
        (loaded.error.status === 403 ? (
          noAccess
        ) : (
          <ErrorState title="Unable to load CA bundles" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        ))}
      {loaded.status === 'ready' &&
        (loaded.data.bundles.length === 0 ? (
          <EmptyState title="No CA bundles yet">Add your firm’s root and issuing CA certificates, then choose the bundle on each internal registry they sign.</EmptyState>
        ) : (
          <ul className="rows" aria-label="CA bundles" data-tour="bundles-list">
            {loaded.data.bundles.map((b) => (
              <li key={b.id}>
                <div className="rows__title">
                  <Link to={`/admin/ca-bundles/${b.id}`}>{b.name}</Link>
                  <span className="rows__source">{b.id}</span>
                </div>
                <div className="rows__meta">
                  <span>{count(b.certificates.length)}</span>
                  <CertificateBadges certs={b.certificates} />
                </div>
              </li>
            ))}
          </ul>
        ))}
    </main>
  )
}

/** Admin → CA bundles → one bundle, or a new one. */
export function CABundlePage() {
  const { id = 'new' } = useParams()
  return <BundleView key={id} id={id} />
}

function BundleView({ id }: { id: string }) {
  const loaded = useLoad(() => (id === 'new' ? Promise.resolve(undefined) : getJSON<CABundle>(`/api/admin/ca-bundles/${id}`)))
  if (loaded.status !== 'ready') {
    return (
      <main className="page">
        {back}
        {loaded.status === 'loading' ? (
          <Skeleton label="Loading the CA bundle" lines={8} />
        ) : loaded.error.status === 404 ? (
          <ErrorState title="No such CA bundle">It may have been deleted.</ErrorState>
        ) : loaded.error.status === 403 ? (
          noAccess
        ) : (
          <ErrorState title="Unable to load the CA bundle" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        )}
      </main>
    )
  }
  return <BundleEditor bundle={loaded.data} onSaved={loaded.retry} />
}

function Certificates({ certs }: { certs: CACertificate[] }) {
  return (
    <ul className="rows" aria-label="Certificates" data-tour="bundle-certificates">
      {certs.map((c) => (
        <li key={c.fingerprint}>
          <div className="rows__title">
            <span className="rows__wrap">{c.subject}</span>
          </div>
          <div className="rows__meta">
            <span className="rows__wrap">Issued by {c.subject === c.issuer ? 'itself' : c.issuer}</span>
            <span>Valid until {day(new Date(c.not_after))}</span>
            <CertificateBadges certs={[c]} />
          </div>
          <code className="rows__wrap rows__source">SHA-256 {c.fingerprint}</code>
        </li>
      ))}
    </ul>
  )
}

function BundleEditor({ bundle, onSaved }: { bundle?: CABundle; onSaved: () => void }) {
  const me = useOutletContext<Me>()
  const navigate = useNavigate()
  const { pathname } = useLocation()
  const pemId = useId()
  const [kept] = useState(() => keptBundle(stepUp.take(sessionStorage, pathname)))
  const canEdit = me.permissions.includes(manage)
  const [draft, setDraft] = useState<BundleDraft | undefined>(() => kept ?? (bundle ? undefined : draftOf(undefined)))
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
    const request = bundle
      ? sendJSON<CABundle>('PUT', `/api/admin/ca-bundles/${bundle.id}`, { ...bodyOf(draft), version: bundle.version })
      : sendJSON<CABundle>('POST', '/api/admin/ca-bundles', { ...bodyOf(draft), id: draft.id })
    request.then(
      (saved) => {
        setSaving(false)
        if (!bundle) return navigate(`/admin/ca-bundles/${saved.id}`, { replace: true })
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
    if (!bundle) return
    setSaving(true)
    sendJSON('DELETE', `/api/admin/ca-bundles/${bundle.id}`).then(
      () => navigate('/admin/ca-bundles'),
      (e: unknown) => {
        setSaving(false)
        setDeleting(false)
        refused(e)
      },
    )
  }
  const field = typeof error?.details.field === 'string' ? error.details.field : ''
  const edit = (patch: Partial<BundleDraft>) => {
    if (draft) setDraft({ ...draft, ...patch })
    if (field && field in patch) setError(undefined)
  }
  const failed = (name: string) => (field === name ? error?.detail : undefined)
  const pemError = failed('pem')
  return (
    <main className="page">
      {back}
      <div className="page__section-header">
        <h1>{bundle ? bundle.name : 'New CA bundle'}</h1>
        {bundle && !draft && canEdit && (
          <div className="settings__actions">
            <Button onClick={() => setDeleting(true)}>Delete</Button>
            <Button variant="primary" onClick={() => setDraft(draftOf(bundle))} data-tour="bundle-edit">
              Edit
            </Button>
          </div>
        )}
      </div>
      {bundle && <ObjectTabs kind="ca_bundle" id={bundle.id} current="details" />}
      {kept && <p className="notice" role="status">You’re signed in again. Your changes are back: check them and save.</p>}
      {draft ? (
        <div className="page__form" data-tour="bundle-form">
          <TextField
            label="Name"
            value={draft.name}
            maxLength={100}
            onChange={(e) => edit({ name: e.target.value, id: bundle || idTouched ? draft.id : idFrom(e.target.value) })}
            error={failed('name')}
            required
          />
          {!bundle && (
            <TextField
              label="ID"
              value={draft.id}
              maxLength={64}
              spellCheck={false}
              help="Registries name the bundle by it. It can’t be changed later."
              onChange={(e) => {
                setIdTouched(true)
                edit({ id: e.target.value })
              }}
              error={failed('id')}
              required
            />
          )}
          <div className="field">
            <label className="field__label" htmlFor={pemId}>
              Certificates
            </label>
            <textarea
              id={pemId}
              className="field__input field__input--area field__input--pem"
              rows={10}
              value={draft.pem}
              onChange={(e) => edit({ pem: e.target.value })}
              aria-describedby={`${pemId}-note`}
              aria-invalid={pemError ? true : undefined}
              spellCheck={false}
              maxLength={65536}
              placeholder="-----BEGIN CERTIFICATE-----"
              required
              data-tour="bundle-pem"
            />
            {pemError ? (
              <p id={`${pemId}-note`} className="field__error">
                <Icon name="alert" />
                {pemError}
              </p>
            ) : (
              <p id={`${pemId}-note`} className="field__help">
                Paste one or more CA certificates in PEM form, up to 64 KB. Never paste a private key: Iglu refuses it.
              </p>
            )}
          </div>
          <TextField label="Notes" value={draft.notes} maxLength={2000} help="Optional. Which CA this is, and who renews it." onChange={(e) => edit({ notes: e.target.value })} error={failed('notes')} />
        </div>
      ) : (
        bundle && (
          <>
            <p className="rows__meta">
              <span className="rows__source">{bundle.id}</span>
              <span>Version {bundle.version}</span>
              <span>{count(bundle.certificates.length)}</span>
            </p>
            {bundle.notes && <p>{bundle.notes}</p>}
            <h2>Certificates</h2>
            <Certificates certs={bundle.certificates} />
          </>
        )
      )}
      {error && !field && (
        <p className="notice notice--error" role="alert">
          {error.detail || 'Unable to save. Check your connection and try again.'}
        </p>
      )}
      {draft && (
        <div className="savebar" role="region" aria-label="Unsaved CA bundle">
          <span>{bundle ? 'Unsaved changes' : 'New CA bundle, not saved'}</span>
          <Button onClick={() => (bundle ? (setDraft(undefined), setError(undefined)) : navigate('/admin/ca-bundles'))}>{bundle ? 'Discard' : 'Cancel'}</Button>
          <Button variant="primary" loading={saving} onClick={save} data-tour="bundle-save">
            {bundle ? 'Save CA bundle' : 'Create CA bundle'}
          </Button>
        </div>
      )}
      {deleting && bundle && (
        <Dialog
          open
          onClose={() => setDeleting(false)}
          title={`Delete ${bundle.name}`}
          footer={
            <>
              <Button onClick={() => setDeleting(false)}>Cancel</Button>
              <Button variant="danger" loading={saving} onClick={remove}>
                Delete CA bundle
              </Button>
            </>
          }
        >
          <p>Iglu refuses while a registry points at it. This cannot be undone.</p>
        </Dialog>
      )}
      <StepUp open={askSignIn} onClose={() => setAskSignIn(false)} draft={draft} />
    </main>
  )
}
