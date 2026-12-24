import { useState } from 'react'
import { Link, useLocation, useOutletContext } from 'react-router'
import { ApiError, getJSON, sendJSON, type Me, type RoleAssignment } from '../api/client'
import { Button, Dialog, EmptyState, ErrorState, Skeleton, StatusBadge } from '../components'
import { expiry, scopeText, who } from './assignmentView'
import { historyPath } from './historyView'
import { hours, providerName } from './profileCopy'
import { RolesTabs } from './Roles'
import './shell.css'
import { StepUp } from './StepUp'
import { useGroups } from './useGroups'
import { useLoad } from './useLoad'

/** Admin → Roles & admins → Assignments: who holds which role, for what and until when (spec §4.1). */
export function Assignments() {
  const me = useOutletContext<Me>()
  const canAssign = me.permissions.includes('roles.assign')
  const loaded = useLoad(() => getJSON<{ assignments: RoleAssignment[] }>('/api/admin/role-assignments'))
  const { names } = useGroups(me)
  // What was just done, here or on the page before this one.
  const arrived = (useLocation().state as { notice?: string } | null)?.notice
  const [notice, setNotice] = useState(arrived)
  const [removing, setRemoving] = useState<RoleAssignment>()
  const now = new Date()

  return (
    <main className="page">
      <div className="page__section-header">
        <h1>Roles &amp; admins</h1>
        {canAssign && (
          <Link to="/admin/assignments/new" className="btn btn--primary" data-tour="give-role">
            Give a role
          </Link>
        )}
      </div>
      <RolesTabs />
      <p className="page__hint">An assignment gives a role to a person or a group, for the whole organisation, some groups or some cost centres.</p>
      {notice && (
        <p className="notice" role="status">
          {notice}
        </p>
      )}
      {loaded.status === 'loading' && <Skeleton label="Loading assignments" lines={6} />}
      {loaded.status === 'error' &&
        (loaded.error.status === 403 ? (
          <ErrorState title="You don’t have access to assignments">{loaded.error.detail || 'Reading assignments needs the roles.read permission.'}</ErrorState>
        ) : (
          <ErrorState title="Unable to load assignments" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        ))}
      {loaded.status === 'ready' && loaded.data.assignments.length === 0 && (
        <EmptyState title="No roles given yet">Nobody holds a role through an assignment. Give a role to a person or a group to start.</EmptyState>
      )}
      {loaded.status === 'ready' && loaded.data.assignments.length > 0 && (
        <ul className="rows" aria-label="Assignments" data-tour="assignments-list">
          {loaded.data.assignments.map((a) => {
            const ends = expiry(a.expires_at, now)
            return (
              <li key={a.id} className="rows__split">
                <div>
                  <div className="rows__title">
                    <Link to={`/admin/roles/${a.role.id}`}>
                      <code>{a.role.name}</code>
                    </Link>
                    <span>{who(a)}</span>
                    {a.status === 'expired' && <StatusBadge tone="neutral">Expired</StatusBadge>}
                    {a.status === 'inactive' && <StatusBadge tone="neutral">Not in effect</StatusBadge>}
                    {a.status === 'not_in_use' && <StatusBadge tone="neutral">Not in use</StatusBadge>}
                    {a.status === 'active' && ends.warn && <StatusBadge tone="info">{ends.text}</StatusBadge>}
                  </div>
                  <div className="rows__meta">
                    <span>{scopeText(a.scope, names)}</span>
                    {!(a.status === 'active' && ends.warn) && <span>{ends.text}</span>}
                    {a.eligible && <span>Only when activated{a.max_activation_hours ? `, for up to ${hours(a.max_activation_hours)} at a time` : ''}</span>}
                    {a.status === 'inactive' && <span>The account does not match the admin account rule</span>}
                    {a.status === 'not_in_use' &&
                      (a.principal_type === (me.company_provider === 'oidc' ? 'oidc_group' : 'entra_group') ? (
                        <span>Groups come from another place now, so nobody is in this one</span>
                      ) : (
                        <span>Roles come only from the groups of the company sign-in, which is {providerName[me.company_provider]}</span>
                      ))}
                    {me.permissions.includes('policies.read') && <Link to={historyPath('role_assignment', a.id)}>History</Link>}
                  </div>
                  {a.reason && <p className="rows__source">{a.reason}</p>}
                </div>
                {canAssign && (
                  <Button aria-label={`Remove ${a.role.name} from ${who(a)}`} onClick={() => setRemoving(a)}>
                    Remove
                  </Button>
                )}
              </li>
            )
          })}
        </ul>
      )}
      {removing && (
        <Remove
          key={removing.id}
          assignment={removing}
          onClose={() => setRemoving(undefined)}
          onRemoved={() => {
            setNotice(`${removing.role.name} removed from ${who(removing)}.`)
            setRemoving(undefined)
            loaded.retry()
          }}
        />
      )}
    </main>
  )
}

/** Taking a role away is confirmed: it takes effect at once. */
function Remove({ assignment, onClose, onRemoved }: { assignment: RoleAssignment; onClose: () => void; onRemoved: () => void }) {
  const [busy, setBusy] = useState(false)
  const [failed, setFailed] = useState<string>()
  const [askSignIn, setAskSignIn] = useState(false)
  const name = `${assignment.role.name} from ${who(assignment)}`

  const remove = () => {
    setBusy(true)
    setFailed(undefined)
    sendJSON<void>('DELETE', `/api/admin/role-assignments/${assignment.id}`).then(onRemoved, (error: unknown) => {
      setBusy(false)
      const { code, detail } = error instanceof ApiError ? error : new ApiError(0)
      if (code === 'step_up_required') setAskSignIn(true)
      else setFailed(detail || 'Unable to remove the role. Check your connection and try again.')
    })
  }

  if (askSignIn) return <StepUp open onClose={onClose} />
  return (
    <Dialog
      open
      onClose={onClose}
      title={`Remove ${name}?`}
      footer={
        <>
          <Button onClick={onClose}>Keep it</Button>
          <Button variant="danger" loading={busy} onClick={remove}>
            Remove role
          </Button>
        </>
      }
    >
      <p>What this assignment gives stops at once. Anything they hold through another assignment stays. You can give the role again later.</p>
      {failed && (
        <p className="notice notice--error" role="alert">
          {failed}
        </p>
      )}
    </Dialog>
  )
}
