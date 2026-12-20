import { useEffect, useState } from 'react'
import { Link, useLocation, useNavigate, useOutletContext, useParams } from 'react-router'
import { ApiError, getJSON, sendJSON, type AdminUser, type Me, type SettingsRegistry, type UserOverride } from '../api/client'
import { Button, Dialog, EmptyState, ErrorState, Select, Skeleton, StatusBadge, TextField } from '../components'
import { FieldList } from './FieldList'
import { dayOf, keptOverride, overrideBody, type OverrideDraft } from './overrideView'
import { stepUp } from './roleDraft'
import './shell.css'
import { StepUp } from './StepUp'
import { useLoad } from './useLoad'
import { usersPath } from './userView'
import { ObjectTabs } from './History'

const inWords = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium' })
const day = (iso: string) => inWords.format(new Date(iso))
const plural = new Intl.PluralRules('en')
const counted = (n: number, one: string, other: string) => `${n} ${plural.select(n) === 'one' ? one : other}`
const back = (
  <Link to="/admin/overrides" className="page__back">
    All overrides
  </Link>
)

/** When an override ends, in words. */
const ending = (o: UserOverride) => (!o.expires_at ? 'No end date' : `${o.active ? 'Ends' : 'Ended'} ${day(o.expires_at)}`)

/** Admin → Overrides: policy fields set for one person, with a reason and an optional end (spec §5.1). */
export function Overrides() {
  const me = useOutletContext<Me>()
  const loaded = useLoad(() => getJSON<{ overrides: UserOverride[] }>('/api/admin/overrides'))
  return (
    <main className="page">
      <div className="page__section-header">
        <h1>Overrides</h1>
        {me.permissions.includes('policies.propose') && (
          <Link to="/admin/overrides/new" className="btn btn--primary" data-tour="overrides-new">
            Give an override
          </Link>
        )}
      </div>
      <p className="page__hint">An override sets fields for one person after all their policies, so it can loosen a restriction for them. Global ceilings still apply.</p>
      {loaded.status === 'loading' && <Skeleton label="Loading overrides" lines={6} />}
      {loaded.status === 'error' &&
        (loaded.error.status === 403 ? (
          <ErrorState title="You don’t have access to overrides">{loaded.error.detail || 'Reading them needs the policies.read permission for the whole organisation.'}</ErrorState>
        ) : (
          <ErrorState title="Unable to load overrides" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        ))}
      {loaded.status === 'ready' &&
        (loaded.data.overrides.length === 0 ? (
          <EmptyState title="No overrides">Everyone gets what their groups’ policies give. Give an override when one person needs something different.</EmptyState>
        ) : (
          <ul className="rows" aria-label="Overrides" data-tour="overrides-list">
            {loaded.data.overrides.map((o) => (
              <li key={o.user_id}>
                <div className="rows__title">
                  <Link to={`/admin/overrides/${o.user_id}`}>{o.user}</Link>
                  {!o.active && <StatusBadge tone="neutral">Ended</StatusBadge>}
                </div>
                <p className="settings__help">{o.reason}</p>
                <div className="rows__meta">
                  <span>{counted(Object.keys(o.fields).length, 'field', 'fields')}</span>
                  <span>{ending(o)}</span>
                </div>
              </li>
            ))}
          </ul>
        ))}
    </main>
  )
}

/** Admin → Overrides → one person's override, or a new one. */
export function OverridePage() {
  const { user = 'new' } = useParams()
  return <OverrideView key={user} user={user} />
}

type Loaded = { registry: SettingsRegistry; override?: UserOverride }

function OverrideView({ user }: { user: string }) {
  const creating = user === 'new'
  const loaded = useLoad<Loaded>(async () => {
    const [fields, override] = await Promise.all([
      getJSON<SettingsRegistry>('/api/admin/policies/fields'),
      creating ? Promise.resolve(undefined) : getJSON<UserOverride>(`/api/admin/overrides/${user}`),
    ])
    // Only fields an override may set: data limits are for restrict policies alone.
    return { registry: { ...fields, settings: fields.settings.filter((d) => d.scopes.includes('user_override')) }, override }
  })
  if (loaded.status !== 'ready') {
    return (
      <main className="page">
        {back}
        {loaded.status === 'loading' ? (
          <Skeleton label="Loading the override" lines={8} />
        ) : loaded.error.status === 404 ? (
          <ErrorState title="No override for this person">It may have been removed.</ErrorState>
        ) : loaded.error.status === 403 ? (
          <ErrorState title="You don’t have access to this override">{loaded.error.detail || 'Reading it needs the policies.read permission.'}</ErrorState>
        ) : (
          <ErrorState title="Unable to load the override" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        )}
      </main>
    )
  }
  return <OverrideEditor registry={loaded.data.registry} override={loaded.data.override} onSaved={loaded.retry} />
}

const own = ['user', 'reason', 'expires_at', 'fields']

function OverrideEditor({ registry, override, onSaved }: Loaded & { onSaved: () => void }) {
  const me = useOutletContext<Me>()
  const navigate = useNavigate()
  const { pathname } = useLocation()
  const [kept] = useState(() => keptOverride(stepUp.take(sessionStorage, pathname), registry.settings))
  const canEdit = me.permissions.includes('policies.propose')
  const [draft, setDraft] = useState<OverrideDraft | undefined>(() => kept ?? (override ? undefined : { user: '', reason: '', ends: '', fields: {} }))
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<ApiError>()
  const [askSignIn, setAskSignIn] = useState(false)
  const [removing, setRemoving] = useState(false)
  const shown: OverrideDraft = draft ?? { user: override!.user_id, reason: override!.reason, ends: dayOf(override!.expires_at), fields: override!.fields }
  const refused = (e: unknown) => {
    const failure = e instanceof ApiError ? e : new ApiError(0)
    if (failure.code === 'step_up_required') setAskSignIn(true)
    else setError(failure)
  }
  const save = () => {
    if (!draft) return
    if (!draft.user) return setError(new ApiError(422, 'Choose the person the override is for.', 'invalid', { field: 'user' }))
    setSaving(true)
    setError(undefined)
    sendJSON<UserOverride>('PUT', `/api/admin/overrides/${draft.user}`, overrideBody(draft, override?.version ?? 0)).then(
      () => {
        setSaving(false)
        if (!override) return navigate(`/admin/overrides/${draft.user}`, { replace: true })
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
    if (!override) return
    setSaving(true)
    sendJSON('DELETE', `/api/admin/overrides/${override.user_id}`).then(
      () => navigate('/admin/overrides'),
      (e: unknown) => {
        setSaving(false)
        setRemoving(false)
        refused(e)
      },
    )
  }
  const field = typeof error?.details.field === 'string' ? error.details.field : ''
  return (
    <main className="page">
      {back}
      <div className="page__section-header">
        <h1>{override ? `Override for ${override.user}` : 'Give an override'}</h1>
        {override && !draft && canEdit && (
          <div className="settings__actions">
            <Button onClick={() => setRemoving(true)}>Remove</Button>
            <Button variant="primary" onClick={() => setDraft(shown)} data-tour="override-edit">
              Edit
            </Button>
          </div>
        )}
      </div>
      {override && <ObjectTabs kind="override" id={override.user_id} current="details" />}
      {override && (
        <p className="rows__meta">
          {!override.active && <StatusBadge tone="neutral">Ended</StatusBadge>}
          <span>{ending(override)}</span>
          <span>Version {override.version}</span>
          {override.updated_by && (
            <span>
              Changed by {override.updated_by} on <time dateTime={override.updated_at}>{day(override.updated_at)}</time>
            </span>
          )}
        </p>
      )}
      {kept && <p className="notice" role="status">You’re signed in again. Your changes are back: check them and save.</p>}
      {draft ? (
        <div className="page__form" data-tour="override-form">
          {!override && <PersonPicker value={draft.user} error={field === 'user' ? error?.detail : undefined} onChange={(id) => setDraft({ ...draft, user: id })} />}
          <TextField
            label="Reason"
            value={draft.reason}
            maxLength={500}
            onChange={(e) => setDraft({ ...draft, reason: e.target.value })}
            help="Required. Say why this person needs something different from their groups."
            error={field === 'reason' ? error?.detail : undefined}
            required
          />
          <TextField
            label="Ends on"
            type="date"
            value={draft.ends}
            onChange={(e) => setDraft({ ...draft, ends: e.target.value })}
            help="Optional. It stops counting at the end of this day. Leave it empty to keep it until someone removes it."
            error={field === 'expires_at' ? error?.detail : undefined}
          />
        </div>
      ) : (
        <p className="page__hint">{override?.reason}</p>
      )}
      <FieldList
        registry={registry}
        fields={shown.fields}
        editable={!!draft}
        failed={field && !own.includes(field) ? { key: field, detail: error?.detail } : undefined}
        emptyTitle="This override sets nothing yet"
        empty="Add the fields it should set below. It needs at least one."
        tour="override"
        onChange={(fields) => setDraft({ ...shown, fields })}
      />
      {error && (!field || field === 'fields') && (
        <p className="notice notice--error" role="alert">
          {error.detail || 'Unable to save. Check your connection and try again.'}
        </p>
      )}
      {draft && (
        <div className="savebar" role="region" aria-label="Unsaved override">
          <span>{override ? 'Unsaved changes' : 'New override, not saved'}</span>
          <Button onClick={() => (override ? (setDraft(undefined), setError(undefined)) : navigate('/admin/overrides'))}>{override ? 'Discard' : 'Cancel'}</Button>
          <Button variant="primary" loading={saving} onClick={save} data-tour="override-save">
            {override ? 'Save override' : 'Give override'}
          </Button>
        </div>
      )}
      {removing && override && (
        <Dialog
          open
          onClose={() => setRemoving(false)}
          title={`Remove the override for ${override.user}`}
          footer={
            <>
              <Button onClick={() => setRemoving(false)}>Cancel</Button>
              <Button variant="danger" loading={saving} onClick={remove}>
                Remove override
              </Button>
            </>
          }
        >
          <p>{override.user} goes back to what their groups’ policies give, at once.</p>
        </Dialog>
      )}
      <StepUp open={askSignIn} onClose={() => setAskSignIn(false)} draft={draft} />
    </main>
  )
}

/** Find the person an override is for, among the active people who have signed in. */
function PersonPicker({ value, error, onChange }: { value: string; error?: string; onChange: (id: string) => void }) {
  const [q, setQ] = useState('')
  const [people, setPeople] = useState<AdminUser[]>([])
  const [failed, setFailed] = useState(false)
  // The list stays while the next one loads, so typing does not make it flicker.
  useEffect(() => {
    let current = true
    const timer = setTimeout(() => {
      getJSON<{ users: AdminUser[] }>(usersPath(q, 'active')).then(
        ({ users }) => {
          if (!current) return
          setPeople(users)
          setFailed(false)
        },
        () => current && setFailed(true),
      )
    }, 300)
    return () => {
      current = false
      clearTimeout(timer)
    }
  }, [q])
  return (
    <>
      <TextField label="Find a person" type="search" placeholder="Name or sign-in name" value={q} onChange={(e) => setQ(e.target.value)} autoComplete="off" spellCheck={false} maxLength={100} />
      <Select label="Person" value={value} onChange={(e) => onChange(e.target.value)} error={error} help={failed ? 'Unable to list people. Reading them needs the users.read permission.' : undefined}>
        <option value="">{people.length === 0 ? 'Nobody matches' : 'Choose a person'}</option>
        {people.map((u) => (
          <option key={u.id} value={u.id}>
            {u.name}
          </option>
        ))}
      </Select>
    </>
  )
}
