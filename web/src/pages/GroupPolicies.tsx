import { useState } from 'react'
import { Link, useOutletContext } from 'react-router'
import { ApiError, getJSON, sendJSON, type Entitlement, type GroupDetail, type Me, type Policy, type SettingsRegistry } from '../api/client'
import { Button, Dialog, EmptyState, ErrorState, Select, Skeleton, StatusBadge } from '../components'
import { historyPath } from './historyView'
import { decided, fromWords } from './policyView'
import { showValue } from './settingsView'
import { StepUp } from './StepUp'
import { useLoad } from './useLoad'

type Loaded = { attached: Policy[]; all: Policy[]; effective: Entitlement[]; registry: SettingsRegistry }

/**
 * A group's policies and its Effective settings (spec §5.1, §5.7). Shown to
 * those who may read policies for the group; others see nothing here.
 */
export function GroupPolicies({ group }: { group: GroupDetail }) {
  const me = useOutletContext<Me>()
  const [attaching, setAttaching] = useState(false)
  const [busy, setBusy] = useState('')
  const [error, setError] = useState<ApiError>()
  const [askSignIn, setAskSignIn] = useState(false)
  const loaded = useLoad<Loaded>(async () => {
    const [{ policies: attached }, { policies: all }, { fields: effective }, registry] = await Promise.all([
      getJSON<{ policies: Policy[] }>(`/api/admin/groups/${group.id}/policies`),
      getJSON<{ policies: Policy[] }>('/api/admin/policies'),
      getJSON<{ fields: Entitlement[] }>(`/api/admin/groups/${group.id}/effective-settings`),
      getJSON<SettingsRegistry>('/api/admin/policies/fields'),
    ])
    return { attached, all, effective, registry }
  })
  if (loaded.status === 'error' && loaded.error.status === 403) return null
  const canChange = me.permissions.includes('policies.propose')
  const refused = (e: unknown) => {
    const failure = e instanceof ApiError ? e : new ApiError(0)
    if (failure.code === 'step_up_required') setAskSignIn(true)
    else setError(failure)
  }
  const change = (method: 'POST' | 'DELETE', path: string, body: unknown, id: string) => {
    setBusy(id)
    setError(undefined)
    sendJSON(method, path, body).then(
      () => {
        setBusy('')
        setAttaching(false)
        loaded.retry()
      },
      (e: unknown) => {
        setBusy('')
        refused(e)
      },
    )
  }
  return (
    <>
      <section aria-labelledby="policies-heading" data-tour="group-policies">
        <div className="page__section-header">
          <h2 id="policies-heading">Policies</h2>
          <div className="page__actions">
            <Link to={historyPath('group_policies', group.id)} className="btn btn--ghost" data-tour="group-policies-history">
              History
            </Link>
            {canChange && loaded.status === 'ready' && (
              <Button onClick={() => setAttaching(true)} data-tour="group-attach">
                Attach a policy
              </Button>
            )}
          </div>
        </div>
        {error && (
          <p className="notice notice--error" role="alert">
            {error.detail || 'Unable to change the policies. Check your connection and try again.'}
          </p>
        )}
        {loaded.status === 'loading' && <Skeleton label="Loading the group’s policies" lines={3} />}
        {loaded.status === 'error' && (
          <ErrorState title="Unable to load the group’s policies" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        )}
        {loaded.status === 'ready' &&
          (loaded.data.attached.length === 0 ? (
            <EmptyState title="No policies on this group">Its members get what the groups above it and Everyone give.</EmptyState>
          ) : (
            <ul className="rows" aria-label="Policies on this group">
              {loaded.data.attached.map((p) => (
                <li key={p.id} className="rows__split">
                  <div className="rows__grow">
                    <div className="rows__title">
                      <Link to={`/admin/policies/${p.id}`}>{p.name}</Link>
                      <StatusBadge tone={p.kind === 'grant' ? 'info' : 'neutral'}>{p.kind === 'grant' ? 'Grant' : 'Restrict'}</StatusBadge>
                    </div>
                  </div>
                  {canChange && (
                    <Button variant="ghost" loading={busy === p.id} aria-label={`Take ${p.name} off this group`} onClick={() => change('DELETE', `/api/admin/groups/${group.id}/policies/${p.id}`, undefined, p.id)}>
                      Take off
                    </Button>
                  )}
                </li>
              ))}
            </ul>
          ))}
      </section>
      {loaded.status === 'ready' && <EffectiveSettings data={loaded.data} />}
      {attaching && loaded.status === 'ready' && (
        <AttachPolicy
          options={loaded.data.all.filter((p) => !loaded.data.attached.some((a) => a.id === p.id))}
          busy={busy === 'attach'}
          onClose={() => setAttaching(false)}
          onAttach={(policy) => change('POST', `/api/admin/groups/${group.id}/policies`, { policy }, 'attach')}
        />
      )}
      <StepUp open={askSignIn} onClose={() => setAskSignIn(false)} />
    </>
  )
}

function EffectiveSettings({ data }: { data: Loaded }) {
  const rows = decided(data.effective)
  return (
    <section aria-labelledby="effective-heading" data-tour="group-effective">
      <h2 id="effective-heading">Effective settings</h2>
      <p className="page__hint">What a member gets through this group, the groups above it and Everyone. Someone in other groups too may get more.</p>
      {rows.length === 0 ? (
        <EmptyState title="Nothing beyond the defaults">No policy that reaches this group sets anything yet.</EmptyState>
      ) : (
        <ul className="rows" aria-label="Effective settings">
          {rows.map(({ field, step }) => {
            const def = data.registry.settings.find((d) => d.key === field.key)
            return (
              <li key={field.key}>
                <div className="rows__title">
                  <span>{def?.label ?? field.key}</span>
                  <strong>{def ? showValue({ ...def, sensitive: false }, field.value) : JSON.stringify(field.value)}</strong>
                </div>
                <div className="rows__meta">
                  <span>{fromWords(step)}</span>
                  <code>{field.key}</code>
                </div>
              </li>
            )
          })}
        </ul>
      )}
    </section>
  )
}

function AttachPolicy({ options, busy, onClose, onAttach }: { options: Policy[]; busy: boolean; onClose: () => void; onAttach: (id: string) => void }) {
  const [picked, setPicked] = useState(options[0]?.id ?? '')
  return (
    <Dialog
      open
      onClose={onClose}
      title="Attach a policy"
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" loading={busy} disabled={!picked} onClick={() => onAttach(picked)}>
            Attach
          </Button>
        </>
      }
    >
      {options.length === 0 ? (
        <p>Every policy is on this group already.</p>
      ) : (
        <>
          <p className="page__hint">It reaches the group’s members and the members of every group below it at once.</p>
          <Select label="Policy" value={picked} onChange={(e) => setPicked(e.target.value)}>
            {options.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name} ({p.kind === 'grant' ? 'grant' : 'restrict'})
              </option>
            ))}
          </Select>
        </>
      )}
    </Dialog>
  )
}
