import { useId, useState } from 'react'
import { Link, useLocation, useNavigate, useOutletContext, useParams } from 'react-router'
import { ApiError, getJSON, sendJSON, type EgressSet, type Me } from '../api/client'
import { Button, Dialog, EmptyState, ErrorState, Skeleton, StatusBadge, TextField } from '../components'
import { domainsFrom, draftOf, idFrom, keptSet, reviewState, type EgressSetDraft } from './egressSetView'
import { FindPerson } from './GiveRole'
import { stepUp } from './roleDraft'
import './shell.css'
import { StepUp } from './StepUp'
import { useLoad } from './useLoad'
import { ObjectTabs } from './History'
import { dateFormat } from '../time'

const manage = 'catalog.egress.manage'
const day = dateFormat({ dateStyle: 'medium', timeZone: 'UTC' }).format
const dueOn = (due: string) => day(new Date(`${due}T00:00:00Z`))
const plural = new Intl.PluralRules('en')
const counted = (n: number, one: string, other: string) => `${n} ${plural.select(n) === 'one' ? one : other}`
const back = (
  <Link to="/admin/egress-sets" className="page__back">
    All egress sets
  </Link>
)
const noAccess = <ErrorState title="You don’t have access to egress sets">Reading them needs the policies.read permission.</ErrorState>

function Review({ due }: { due: string }) {
  const state = reviewState(due)
  if (state === 'overdue') return <StatusBadge tone="danger">{`Review overdue since ${dueOn(due)}`}</StatusBadge>
  if (state === 'soon') return <StatusBadge tone="info">{`Review due ${dueOn(due)}`}</StatusBadge>
  return <span>Review by {dueOn(due)}</span>
}

/** Admin → Egress sets: named lists of destinations that policies give igloos in allowlist mode (spec §7.6). */
export function EgressSets() {
  const me = useOutletContext<Me>()
  const loaded = useLoad(() => getJSON<{ sets: EgressSet[] }>('/api/admin/egress-sets'))
  return (
    <main className="page">
      <div className="page__section-header">
        <h1>Egress sets</h1>
        {me.permissions.includes(manage) && (
          <Link to="/admin/egress-sets/new" className="btn btn--primary" data-tour="egress-sets-new">
            New egress set
          </Link>
        )}
      </div>
      <p className="page__hint">An igloo in allowlist mode reaches the domains of the sets its policies name. Each set has an owner who reviews it by its date.</p>
      {loaded.status === 'loading' && <Skeleton label="Loading egress sets" lines={6} />}
      {loaded.status === 'error' &&
        (loaded.error.status === 403 ? (
          noAccess
        ) : (
          <ErrorState title="Unable to load egress sets" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        ))}
      {loaded.status === 'ready' &&
        (loaded.data.sets.length === 0 ? (
          <EmptyState title="No egress sets yet">Create one to let igloos in allowlist mode reach a group of sites, such as a language’s package docs.</EmptyState>
        ) : (
          <ul className="rows" aria-label="Egress sets" data-tour="egress-sets-list">
            {loaded.data.sets.map((s) => (
              <li key={s.id}>
                <div className="rows__title">
                  <Link to={`/admin/egress-sets/${s.id}`}>{s.name}</Link>
                  <span className="rows__source">{s.id}</span>
                </div>
                {s.description && <p className="settings__help">{s.description}</p>}
                <div className="rows__meta">
                  <span>{counted(s.domains.length, 'domain', 'domains')}</span>
                  <span>{s.owner ? `Owned by ${s.owner.name}` : 'No owner'}</span>
                  <Review due={s.review_due} />
                </div>
              </li>
            ))}
          </ul>
        ))}
    </main>
  )
}

/** Admin → Egress sets → one set, or a new one. */
export function EgressSetPage() {
  const { id = 'new' } = useParams()
  return <EgressSetView key={id} id={id} />
}

function EgressSetView({ id }: { id: string }) {
  const loaded = useLoad(() => (id === 'new' ? Promise.resolve(undefined) : getJSON<EgressSet>(`/api/admin/egress-sets/${id}`)))
  if (loaded.status !== 'ready') {
    return (
      <main className="page">
        {back}
        {loaded.status === 'loading' ? (
          <Skeleton label="Loading the egress set" lines={8} />
        ) : loaded.error.status === 404 ? (
          <ErrorState title="No such egress set">It may have been deleted.</ErrorState>
        ) : loaded.error.status === 403 ? (
          noAccess
        ) : (
          <ErrorState title="Unable to load the egress set" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        )}
      </main>
    )
  }
  return <EgressSetEditor set={loaded.data} onSaved={loaded.retry} />
}

function EgressSetEditor({ set, onSaved }: { set?: EgressSet; onSaved: () => void }) {
  const me = useOutletContext<Me>()
  const navigate = useNavigate()
  const { pathname } = useLocation()
  const domainsId = useId()
  const [kept] = useState(() => keptSet(stepUp.take(sessionStorage, pathname)))
  const canEdit = me.permissions.includes(manage)
  const [draft, setDraft] = useState<EgressSetDraft | undefined>(() => kept ?? (set ? undefined : draftOf(undefined, { id: me.id, name: me.display_name })))
  const [idTouched, setIdTouched] = useState(false)
  const [choosingOwner, setChoosingOwner] = useState(false)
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
    const body = { name: draft.name, description: draft.description, domains: domainsFrom(draft.domains), owner: draft.owner?.id ?? '', review_due: draft.review_due }
    const request = set
      ? sendJSON<EgressSet>('PUT', `/api/admin/egress-sets/${set.id}`, { ...body, version: set.version })
      : sendJSON<EgressSet>('POST', '/api/admin/egress-sets', { ...body, id: draft.id })
    request.then(
      (saved) => {
        setSaving(false)
        if (!set) return navigate(`/admin/egress-sets/${saved.id}`, { replace: true })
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
    if (!set) return
    setSaving(true)
    sendJSON('DELETE', `/api/admin/egress-sets/${set.id}`).then(
      () => navigate('/admin/egress-sets'),
      (e: unknown) => {
        setSaving(false)
        setDeleting(false)
        refused(e)
      },
    )
  }
  const field = typeof error?.details.field === 'string' ? error.details.field : ''
  const edit = (patch: Partial<EgressSetDraft>) => {
    if (draft) setDraft({ ...draft, ...patch })
    if (field && field in patch) setError(undefined)
  }
  const failed = (name: string) => (field === name ? error?.detail : undefined)
  return (
    <main className="page">
      {back}
      <div className="page__section-header">
        <h1>{set ? set.name : 'New egress set'}</h1>
        {set && !draft && canEdit && (
          <div className="settings__actions">
            <Button onClick={() => setDeleting(true)}>Delete</Button>
            <Button variant="primary" onClick={() => setDraft(draftOf(set, { id: me.id, name: me.display_name }))} data-tour="egress-set-edit">
              Edit
            </Button>
          </div>
        )}
      </div>
      {set && <ObjectTabs kind="egress_set" id={set.id} current="details" />}
      {kept && <p className="notice" role="status">You’re signed in again. Your changes are back: check them and save.</p>}
      {draft ? (
        <div className="page__form" data-tour="egress-set-form">
          <TextField
            label="Name"
            value={draft.name}
            maxLength={100}
            onChange={(e) => edit({ name: e.target.value, id: set || idTouched ? draft.id : idFrom(e.target.value) })}
            error={failed('name')}
            required
          />
          {!set && (
            <TextField
              label="ID"
              value={draft.id}
              maxLength={64}
              spellCheck={false}
              help="Policies and igloos name the set by it. It can’t be changed later."
              onChange={(e) => {
                setIdTouched(true)
                edit({ id: e.target.value })
              }}
              error={failed('id')}
              required
            />
          )}
          <TextField label="Description" value={draft.description} maxLength={500} help="Optional. Say what the sites are for." onChange={(e) => edit({ description: e.target.value })} error={failed('description')} />
          <div className="field">
            <label className="field__label" htmlFor={domainsId}>
              Domains
            </label>
            <textarea
              id={domainsId}
              className="field__input field__input--area field__input--pem"
              rows={6}
              value={draft.domains}
              onChange={(e) => edit({ domains: e.target.value })}
              aria-invalid={failed('domains') ? true : undefined}
              aria-describedby={`${domainsId}-note`}
              placeholder={'docs.python.org\n*.readthedocs.io'}
              spellCheck={false}
              maxLength={20_000}
              data-tour="egress-set-domains"
            />
            <p id={`${domainsId}-note`} className={failed('domains') ? 'field__error' : 'field__help'}>
              {failed('domains') ?? 'One per line or separated by commas. A domain alone means port 443; add :port for another. *.example.com covers its subdomains.'}
            </p>
          </div>
          {draft.owner && !choosingOwner ? (
            <div className="field">
              <span className="field__label">Owner</span>
              <ul className="rows" aria-label="Owner chosen">
                <li className="rows__split">
                  <div>
                    <span>{draft.owner.name}</span>
                  </div>
                  <Button onClick={() => setChoosingOwner(true)} data-tour="egress-set-owner">
                    Change owner
                  </Button>
                </li>
              </ul>
            </div>
          ) : (
            <FindPerson
              label="Owner"
              help="The person who keeps the set current. Search by name, email or login."
              tour="egress-set-owner-search"
              error={failed('owner')}
              onChoose={(p) => {
                edit({ owner: { id: p.id, name: p.name } })
                setChoosingOwner(false)
              }}
            />
          )}
          <TextField label="Review by" type="date" value={draft.review_due} onChange={(e) => edit({ review_due: e.target.value })} help="The owner checks the domains are still needed by this date." error={failed('review_due')} required />
        </div>
      ) : (
        set && (
          <>
            {set.description && <p className="page__hint">{set.description}</p>}
            <p className="rows__meta">
              <span className="rows__source">{set.id}</span>
              <span>{set.owner ? `Owned by ${set.owner.name}` : 'No owner'}</span>
              <Review due={set.review_due} />
              <span>Version {set.version}</span>
            </p>
            <h2>Domains</h2>
            <ul className="rows" aria-label="Domains" data-tour="egress-set-domain-list">
              {set.domains.map((d) => (
                <li key={d}>
                  <code>{d}</code>
                </li>
              ))}
            </ul>
          </>
        )
      )}
      {error && !field && (
        <p className="notice notice--error" role="alert">
          {error.detail || 'Unable to save. Check your connection and try again.'}
        </p>
      )}
      {draft && (
        <div className="savebar" role="region" aria-label="Unsaved egress set">
          <span>{set ? 'Unsaved changes' : 'New egress set, not saved'}</span>
          <Button onClick={() => (set ? (setDraft(undefined), setError(undefined), setChoosingOwner(false)) : navigate('/admin/egress-sets'))}>{set ? 'Discard' : 'Cancel'}</Button>
          <Button variant="primary" loading={saving} onClick={save} data-tour="egress-set-save">
            {set ? 'Save egress set' : 'Create egress set'}
          </Button>
        </div>
      )}
      {deleting && set && (
        <Dialog
          open
          onClose={() => setDeleting(false)}
          title={`Delete ${set.name}`}
          footer={
            <>
              <Button onClick={() => setDeleting(false)}>Cancel</Button>
              <Button variant="danger" loading={saving} onClick={remove}>
                Delete egress set
              </Button>
            </>
          }
        >
          <p>Iglu refuses while a policy or an igloo still names it. This cannot be undone.</p>
        </Dialog>
      )}
      <StepUp open={askSignIn} onClose={() => setAskSignIn(false)} draft={draft} />
    </main>
  )
}
