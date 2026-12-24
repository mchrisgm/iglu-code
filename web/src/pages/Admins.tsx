import { useState } from 'react'
import { Link, useOutletContext } from 'react-router'
import { ApiError, getJSON, sendJSON, type Admin, type Me } from '../api/client'
import { Button, Dialog, EmptyState, ErrorState, Skeleton, StatusBadge, Time } from '../components'
import { adminSessions, expiry, heldThrough, scopeText } from './assignmentView'
import { providerName } from './profileCopy'
import { RolesTabs } from './Roles'
import './shell.css'
import { StepUp } from './StepUp'
import { useGroups } from './useGroups'
import { useLoad } from './useLoad'
import { dateFormat } from '../time'

const dateTime = dateFormat({ dateStyle: 'medium', timeStyle: 'short' })
const list = new Intl.ListFormat(undefined, { type: 'conjunction' })

function When({ at }: { at: string }) {
  return <Time at={at}>{dateTime.format(new Date(at))}</Time>
}

/** Admin → Roles & admins → Admins: everyone who holds a role, how, and their admin sessions (spec §4.1). */
export function Admins() {
  const me = useOutletContext<Me>()
  const canSignOut = me.permissions.includes('users.suspend')
  const loaded = useLoad(() => getJSON<{ admins: Admin[] }>('/api/admin/admins'))
  const { names } = useGroups(me)
  const [notice, setNotice] = useState<string>()
  const [signingOut, setSigningOut] = useState<Admin>()
  const now = new Date()

  return (
    <main className="page">
      <div className="page__section-header">
        <h1>Roles &amp; admins</h1>
      </div>
      <RolesTabs />
      <p className="page__hint">Everyone who holds a role and has signed in with their company account, with how they hold it.</p>
      {notice && (
        <p className="notice" role="status">
          {notice}
        </p>
      )}
      {loaded.status === 'loading' && <Skeleton label="Loading the admin directory" lines={6} />}
      {loaded.status === 'error' &&
        (loaded.error.status === 403 ? (
          <ErrorState title="You don’t have access to the admin directory">{loaded.error.detail || 'Reading it needs the roles.read permission.'}</ErrorState>
        ) : (
          <ErrorState title="Unable to load the admin directory" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        ))}
      {loaded.status === 'ready' && loaded.data.admins.length === 0 && (
        <EmptyState title="Nobody holds a role yet">People appear here once they hold a role and have signed in with their company account.</EmptyState>
      )}
      {loaded.status === 'ready' && loaded.data.admins.length > 0 && (
        <ul className="rows" aria-label="Admins" data-tour="admins-list">
          {loaded.data.admins.map((a) => (
            <li key={a.user_id} className="rows__split">
              <div className="rows__grow">
                <div className="rows__title">
                  <span>{a.name}</span>
                  <span className="rows__source">{a.login}</span>
                </div>
                <div className="rows__meta">
                  <span>Signs in with {list.format(a.providers.map((p) => providerName[p]))}</span>
                  <span>
                    {adminSessions(a.admin_sessions)}
                    {a.last_active_at && (
                      <>
                        , last active <When at={a.last_active_at} />
                      </>
                    )}
                  </span>
                  <span data-tour="admins-last-action">
                    {a.last_admin_action_at ? (
                      <>
                        Last admin action <When at={a.last_admin_action_at} />
                      </>
                    ) : (
                      'No admin action on record'
                    )}
                  </span>
                </div>
                <ul className="held" aria-label={`Roles of ${a.name}`}>
                  {a.roles.map((r) => {
                    const ends = expiry(r.expires_at, now)
                    return (
                      <li key={r.assignment_id ?? r.principal_type} className="rows__meta">
                        <span>
                          <Link to={`/admin/roles/${r.role.id}`}>
                            <code>{r.role.name}</code>
                          </Link>
                          {r.inherits.length > 0 && ` (inherits ${r.inherits.join(', ')})`}
                        </span>
                        <span>{heldThrough(r, names)}</span>
                        <span>{scopeText(r.scope, names)}</span>
                        {r.expires_at && (ends.warn ? <StatusBadge tone="info">{ends.text}</StatusBadge> : <span>{ends.text}</span>)}
                        {r.eligible &&
                          (r.active_until ? (
                            <span>
                              Active until <When at={r.active_until} />
                            </span>
                          ) : (
                            <span>Only when activated</span>
                          ))}
                        {!r.in_effect && <span>Not in effect: the account does not match the admin account rule</span>}
                      </li>
                    )
                  })}
                </ul>
              </div>
              {canSignOut && a.user_id !== me.id && (
                <Button aria-label={`Sign ${a.name} out everywhere`} onClick={() => setSigningOut(a)}>
                  Sign out everywhere
                </Button>
              )}
            </li>
          ))}
        </ul>
      )}
      {signingOut && (
        <SignOut
          key={signingOut.user_id}
          person={{ id: signingOut.user_id, name: signingOut.name }}
          onClose={() => setSigningOut(undefined)}
          onDone={() => {
            setNotice(`${signingOut.name} is signed out everywhere.`)
            setSigningOut(undefined)
            loaded.retry()
          }}
        />
      )}
    </main>
  )
}

/** Signing someone out interrupts their work, so it is confirmed, and the dialog says what it does not do. */
export function SignOut({ person, onClose, onDone }: { person: { id: string; name: string }; onClose: () => void; onDone: () => void }) {
  const [busy, setBusy] = useState(false)
  const [failed, setFailed] = useState<string>()
  const [askSignIn, setAskSignIn] = useState(false)

  const signOut = () => {
    setBusy(true)
    setFailed(undefined)
    sendJSON<void>('POST', `/api/admin/admins/${person.id}/revoke-sessions`).then(onDone, (error: unknown) => {
      setBusy(false)
      const { code, detail } = error instanceof ApiError ? error : new ApiError(0)
      if (code === 'step_up_required') setAskSignIn(true)
      else setFailed(detail || 'Unable to sign them out. Check your connection and try again.')
    })
  }

  if (askSignIn) return <StepUp open onClose={onClose} />
  return (
    <Dialog
      open
      onClose={onClose}
      title={`Sign ${person.name} out everywhere?`}
      footer={
        <>
          <Button onClick={onClose}>Keep them signed in</Button>
          <Button variant="danger" loading={busy} onClick={signOut}>
            Sign out everywhere
          </Button>
        </>
      }
    >
      <p>Every session of theirs ends at once, on every device. They keep their roles and can sign in again. To stop that, remove their roles.</p>
      {failed && (
        <p className="notice notice--error" role="alert">
          {failed}
        </p>
      )}
    </Dialog>
  )
}
