import { useState } from 'react'
import { Link, useLocation, useNavigate, useOutletContext, useParams } from 'react-router'
import { ApiError, getJSON, sendJSON, type Me, type Policy, type SettingsRegistry } from '../api/client'
import { Button, Dialog, EmptyState, ErrorState, Select, Skeleton, StatusBadge, TextField } from '../components'
import { keptDraft, newDraft, type PolicyDraft } from './policyView'
import { FieldList } from './FieldList'
import { stepUp } from './roleDraft'
import './shell.css'
import { StepUp } from './StepUp'
import { useLoad } from './useLoad'
import { ObjectTabs } from './History'

const kindName = { grant: 'Grant', restrict: 'Restrict' } as const
const back = (
  <Link to="/admin/policies" className="page__back">
    All policies
  </Link>
)

/** Admin → Policies: named bundles of policy-field values that grant or restrict (spec §5.1, §5.2). */
export function Policies() {
  const me = useOutletContext<Me>()
  const loaded = useLoad(() => getJSON<{ policies: Policy[] }>('/api/admin/policies'))
  return (
    <main className="page">
      <div className="page__section-header">
        <h1>Policies</h1>
        {me.permissions.includes('policies.propose') && (
          <Link to="/admin/policies/new" className="btn btn--primary" data-tour="policies-new">
            New policy
          </Link>
        )}
      </div>
      <p className="page__hint">A policy does nothing until it is attached to a group. A grant adds what people may do; a restriction caps it.</p>
      {loaded.status === 'loading' && <Skeleton label="Loading policies" lines={6} />}
      {loaded.status === 'error' &&
        (loaded.error.status === 403 ? (
          <ErrorState title="You don’t have access to policies">{loaded.error.detail || 'Reading them needs the policies.read permission.'}</ErrorState>
        ) : (
          <ErrorState title="Unable to load policies" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        ))}
      {loaded.status === 'ready' &&
        (loaded.data.policies.length === 0 ? (
          <EmptyState title="No policies yet">Create one to give a group bigger igloos, more network access or other features.</EmptyState>
        ) : (
          <ul className="rows" aria-label="Policies" data-tour="policies-list">
            {loaded.data.policies.map((p) => (
              <li key={p.id}>
                <div className="rows__title">
                  <Link to={`/admin/policies/${p.id}`}>{p.name}</Link>
                  <StatusBadge tone={p.kind === 'grant' ? 'info' : 'neutral'}>{kindName[p.kind]}</StatusBadge>
                  {p.builtin && <StatusBadge tone="neutral">Built-in</StatusBadge>}
                </div>
                {p.description && <p className="settings__help">{p.description}</p>}
                <div className="rows__meta">
                  <span>{counted(Object.keys(p.fields).length, 'field', 'fields')}</span>
                  <span>{p.attached === 0 ? 'Not attached to any group' : `On ${counted(p.attached, 'group', 'groups')}`}</span>
                  <span>Version {p.version}</span>
                </div>
              </li>
            ))}
          </ul>
        ))}
    </main>
  )
}

const plural = new Intl.PluralRules('en')
const counted = (n: number, one: string, other: string) => `${n} ${plural.select(n) === 'one' ? one : other}`

/** Admin → Policies → one policy: what it sets, and the editor for it. */
export function PolicyPage() {
  const { id = 'new' } = useParams()
  return <PolicyView key={id} id={id} />
}

type Loaded = { registry: SettingsRegistry; policy?: Policy }

function PolicyView({ id }: { id: string }) {
  const creating = id === 'new'
  const loaded = useLoad<Loaded>(async () => {
    const [registry, policy] = await Promise.all([
      getJSON<SettingsRegistry>('/api/admin/policies/fields'),
      creating ? Promise.resolve(undefined) : getJSON<Policy>(`/api/admin/policies/${id}`),
    ])
    return { registry, policy }
  })
  if (loaded.status !== 'ready') {
    return (
      <main className="page">
        {back}
        {loaded.status === 'loading' ? (
          <Skeleton label="Loading the policy" lines={8} />
        ) : loaded.error.status === 404 ? (
          <ErrorState title="No such policy">It may have been deleted.</ErrorState>
        ) : loaded.error.status === 403 ? (
          <ErrorState title="You don’t have access to policies">{loaded.error.detail || 'Reading them needs the policies.read permission.'}</ErrorState>
        ) : (
          <ErrorState title="Unable to load the policy" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        )}
      </main>
    )
  }
  return <PolicyEditor registry={loaded.data.registry} policy={loaded.data.policy} onSaved={loaded.retry} />
}

function PolicyEditor({ registry, policy, onSaved }: Loaded & { onSaved: () => void }) {
  const me = useOutletContext<Me>()
  const navigate = useNavigate()
  const { pathname } = useLocation()
  const [kept] = useState(() => keptDraft(stepUp.take(sessionStorage, pathname), registry.settings))
  const canEdit = me.permissions.includes('policies.propose') && !policy?.builtin
  const [draft, setDraft] = useState<PolicyDraft | undefined>(() =>
    kept ?? (policy ? undefined : newDraft()),
  )
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<ApiError>()
  const [askSignIn, setAskSignIn] = useState(false)
  const [deleting, setDeleting] = useState(false)
  const shown = draft ?? (policy && { name: policy.name, description: policy.description, kind: policy.kind, fields: policy.fields })!
  const set = (fields: Record<string, unknown>) => setDraft({ ...shown, fields })
  const refused = (e: unknown) => {
    const failure = e instanceof ApiError ? e : new ApiError(0)
    if (failure.code === 'step_up_required') setAskSignIn(true)
    else setError(failure)
  }
  const save = () => {
    if (!draft) return
    setSaving(true)
    setError(undefined)
    const request = policy
      ? sendJSON<Policy>('PUT', `/api/admin/policies/${policy.id}`, { ...draft, version: policy.version })
      : sendJSON<Policy>('POST', '/api/admin/policies', draft)
    request.then(
      (saved) => {
        setSaving(false)
        if (!policy) return navigate(`/admin/policies/${saved.id}`, { replace: true })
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
    if (!policy) return
    setSaving(true)
    sendJSON('DELETE', `/api/admin/policies/${policy.id}`).then(
      () => navigate('/admin/policies'),
      (e: unknown) => {
        setSaving(false)
        setDeleting(false)
        refused(e)
      },
    )
  }
  const field = typeof error?.details.field === 'string' ? error.details.field : ''
  return (
    <main className="page">
      {back}
      <div className="page__section-header">
        <h1>{policy ? policy.name : 'New policy'}</h1>
        {policy && !draft && canEdit && (
          <div className="settings__actions">
            {policy.attached === 0 && <Button onClick={() => setDeleting(true)}>Delete</Button>}
            <Button variant="primary" onClick={() => setDraft({ name: policy.name, description: policy.description, kind: policy.kind, fields: policy.fields })} data-tour="policy-edit">
              Edit
            </Button>
          </div>
        )}
      </div>
      {policy && <ObjectTabs kind="policy" id={policy.id} current="details" />}
      {policy && (
        <p className="rows__meta">
          <StatusBadge tone={policy.kind === 'grant' ? 'info' : 'neutral'}>{kindName[policy.kind]}</StatusBadge>
          {policy.builtin && <StatusBadge tone="neutral">Built-in</StatusBadge>}
          <span>Version {policy.version}</span>
          <span>{policy.attached === 0 ? 'Not attached to any group' : `On ${counted(policy.attached, 'group', 'groups')}`}</span>
        </p>
      )}
      {kept && <p className="notice" role="status">You’re signed in again. Your changes are back: check them and save.</p>}
      {draft ? (
        <div className="page__form" data-tour="policy-form">
          <TextField label="Name" value={draft.name} maxLength={80} onChange={(e) => setDraft({ ...draft, name: e.target.value })} error={field === 'name' ? error?.detail : undefined} required />
          <TextField label="Description" value={draft.description} maxLength={500} onChange={(e) => setDraft({ ...draft, description: e.target.value })} help="Optional. Say who it is for." error={field === 'description' ? error?.detail : undefined} />
          <Select label="Kind" value={draft.kind} onChange={(e) => setDraft({ ...draft, kind: e.target.value === 'restrict' ? 'restrict' : 'grant' })}>
            <option value="grant">Grant: adds what people may do</option>
            <option value="restrict">Restrict: caps what grants give</option>
          </Select>
        </div>
      ) : (
        policy?.description && <p className="page__hint">{policy.description}</p>
      )}
      <FieldList
        registry={registry}
        fields={shown.fields}
        editable={!!draft}
        failed={field ? { key: field, detail: error?.detail } : undefined}
        empty={draft ? 'Add the fields it should set below.' : 'People on its groups get nothing from it.'}
        emptyTitle="This policy sets nothing"
        tour="policy"
        onChange={set}
      />
      {error && !field && (
        <p className="notice notice--error" role="alert">
          {error.detail || 'Unable to save. Check your connection and try again.'}
        </p>
      )}
      {draft && (
        <div className="savebar" role="region" aria-label="Unsaved policy">
          <span>{policy ? 'Unsaved changes' : 'New policy, not saved'}</span>
          <Button onClick={() => (policy ? (setDraft(undefined), setError(undefined)) : navigate('/admin/policies'))}>{policy ? 'Discard' : 'Cancel'}</Button>
          <Button variant="primary" loading={saving} onClick={save} data-tour="policy-save">
            {policy ? 'Save policy' : 'Create policy'}
          </Button>
        </div>
      )}
      {deleting && policy && (
        <Dialog
          open
          onClose={() => setDeleting(false)}
          title={`Delete ${policy.name}`}
          footer={
            <>
              <Button onClick={() => setDeleting(false)}>Cancel</Button>
              <Button variant="danger" loading={saving} onClick={remove}>
                Delete policy
              </Button>
            </>
          }
        >
          <p>It is on no group, so nobody loses anything. This cannot be undone.</p>
        </Dialog>
      )}
      <StepUp open={askSignIn} onClose={() => setAskSignIn(false)} draft={draft} />
    </main>
  )
}
