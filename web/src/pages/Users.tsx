import { useEffect, useRef, useState } from 'react'
import { Link, useOutletContext, useSearchParams } from 'react-router'
import { ApiError, getJSON, sendJSON, type AdminUser, type Me } from '../api/client'
import { Button, Dialog, EmptyState, ErrorState, Select, Skeleton, StatusBadge, TextField, Time } from '../components'
import { SignOut } from './Admins'
import { providerName } from './profileCopy'
import './shell.css'
import { StepUp } from './StepUp'
import { UserDefinitions } from './UserDefinitions'
import { MergeUser } from './MergeUser'
import { UnlinkAccount } from './UnlinkAccount'
import { about, standing, usersPath } from './userView'
import { dateFormat } from '../time'

const dateTime = dateFormat({ dateStyle: 'medium', timeStyle: 'short' })

type Found = { users: AdminUser[]; more: boolean }
type Doing = { what: 'suspend' | 'sign-out' | 'merge' | 'unlink' | 'saved' | 'step-up'; user: AdminUser }

/** Admin → Users: find a person, see their accounts and standing, suspend, reinstate or sign them out (spec §4). */
export function Users() {
  const me = useOutletContext<Me>()
  // Search (spec §29.2) links to a person as ?q=<email>.
  const [params] = useSearchParams()
  const [q, setQ] = useState(() => params.get('q') ?? '')
  const [status, setStatus] = useState('')
  const [found, setFound] = useState<Found>()
  const [error, setError] = useState<ApiError>()
  const [attempt, setAttempt] = useState(0)
  const [notice, setNotice] = useState<{ text: string; failed?: boolean }>()
  const [doing, setDoing] = useState<Doing>()
  const typing = useRef(false)
  const path = usersPath(q, status)

  // The list stays while the next one loads, so typing does not make it flicker.
  useEffect(() => {
    let current = true
    const timer = setTimeout(
      () => {
        getJSON<Found>(path).then(
          (data) => {
            if (!current) return
            setFound(data)
            setError(undefined)
          },
          (e: unknown) => current && setError(e instanceof ApiError ? e : new ApiError(0)),
        )
      },
      typing.current ? 300 : 0,
    )
    typing.current = false
    return () => {
      current = false
      clearTimeout(timer)
    }
  }, [path, attempt])

  const done = (text: string) => {
    setDoing(undefined)
    setNotice({ text })
    setAttempt((n) => n + 1)
  }
  // Letting someone back in is undone by suspending them again, so it asks nothing first.
  const reinstate = (user: AdminUser) => {
    setNotice(undefined)
    sendJSON<{ message: string } | undefined>('POST', `/api/admin/users/${user.id}/reinstate`).then(
      (still) => done(still ? `${user.name} cannot sign in yet. ${still.message}` : `${user.name} can sign in again.`),
      (e: unknown) => {
        const { code, detail } = e instanceof ApiError ? e : new ApiError(0)
        if (code === 'step_up_required') setDoing({ what: 'step-up', user })
        else setNotice({ text: detail || `Unable to reinstate ${user.name}. Check your connection and try again.`, failed: true })
      },
    )
  }

  return (
    <main className="page">
      <div className="page__section-header">
        <h1>Users</h1>
        {me.permissions.includes('users.preprovision') && (
          <div className="page__actions">
            <Link to="/admin/users/pending" className="btn btn--secondary" data-tour="users-invitations">
              Invitations
            </Link>
          </div>
        )}
      </div>
      <p className="page__hint">Everyone who has signed in to Iglu, with their accounts and whether they can sign in.</p>
      <div className="filters" role="search">
        <TextField
          label="Search"
          type="search"
          placeholder="Name or sign-in name"
          value={q}
          onChange={(e) => {
            typing.current = true
            setQ(e.target.value)
          }}
          autoComplete="off"
          spellCheck={false}
          maxLength={100}
          data-tour="users-search"
        />
        <Select label="Status" value={status} onChange={(e) => setStatus(e.target.value)}>
          <option value="">Everyone</option>
          <option value="active">Active</option>
          <option value="suspended">Suspended</option>
        </Select>
      </div>
      {notice && (
        <p className={notice.failed ? 'notice notice--error' : 'notice'} role={notice.failed ? 'alert' : 'status'}>
          {notice.text}
        </p>
      )}
      {error ? (
        error.status === 403 ? (
          <ErrorState title="You don’t have access to the list of people">{error.detail || 'Reading it needs the users.read permission.'}</ErrorState>
        ) : (
          <ErrorState title="Unable to load people" onRetry={() => setAttempt((n) => n + 1)}>
            Check your connection and try again.
          </ErrorState>
        )
      ) : !found ? (
        <Skeleton label="Loading people" lines={6} />
      ) : found.users.length === 0 ? (
        q.trim() || status ? (
          <EmptyState
            title={q.trim() ? `No people match “${q.trim()}”` : 'Nobody is suspended'}
            action={
              q.trim() ? (
                <Button onClick={() => setQ('')}>Clear search</Button>
              ) : undefined
            }
          >
            {q.trim() ? 'Check the spelling, or search for part of their name or sign-in name. Someone who has never signed in is not listed.' : 'People appear here when a person, a sign-in provider or the SCIM directory suspends them.'}
          </EmptyState>
        ) : (
          <EmptyState title="Nobody to show yet">People appear here once they have signed in.</EmptyState>
        )
      ) : (
        <>
          <ul className="rows" aria-label="Users" data-tour="users-list">
            {found.users.map((u) => (
              <li key={u.id} className="rows__split">
                <div className="rows__grow">
                  <div className="rows__title">
                    <span>{u.name}</span>
                    {u.status === 'suspended' && <StatusBadge tone={u.suspended_by === 'merged' ? 'neutral' : 'danger'}>{standing(u)}</StatusBadge>}
                  </div>
                  <div className="rows__meta">
                    {u.accounts.map((a) => (
                      <span key={a.provider}>
                        {providerName[a.provider]} {a.login}
                        {!a.active && ' (disabled)'}
                      </span>
                    ))}
                  </div>
                  <div className="rows__meta">
                    {about(u) && <span>{about(u)}</span>}
                    <span>
                      {u.last_login_at ? (
                        <>
                          Last signed in <Time at={u.last_login_at}>{dateTime.format(new Date(u.last_login_at))}</Time>
                        </>
                      ) : (
                        'Never signed in'
                      )}
                    </span>
                  </div>
                  {u.suspended_by === 'provider' && <p className="rows__meta">They come back when they can sign in with that provider again.</p>}
                  {u.suspended_by === 'directory' && <p className="rows__meta">The identity provider says that they left. They come back when it has them as active again.</p>}
                </div>
                <Link to={`/admin/users/${u.id}/first-day`} className="btn btn--ghost" aria-label={`Preview ${u.name}'s first day`}>
                  First day
                </Link>
                {u.saved_definitions > 0 && (
                  <Button aria-label={`Saved igloos of ${u.name}`} onClick={() => setDoing({ what: 'saved', user: u })} data-tour="users-saved-igloos">
                    Saved igloos
                  </Button>
                )}
                {u.status === 'active' && (u.can_suspend || u.can_merge) && (
                  <div className="page__actions">
                    {u.can_suspend && (
                      <>
                        <Button aria-label={`Sign ${u.name} out everywhere`} onClick={() => setDoing({ what: 'sign-out', user: u })}>
                          Sign out everywhere
                        </Button>
                        <Button aria-label={`Suspend ${u.name}`} onClick={() => setDoing({ what: 'suspend', user: u })}>
                          Suspend
                        </Button>
                      </>
                    )}
                    {u.can_merge && u.accounts.length > 1 && (
                      <Button aria-label={`Unlink an account of ${u.name}`} onClick={() => setDoing({ what: 'unlink', user: u })} data-tour="users-unlink">
                        Unlink…
                      </Button>
                    )}
                    {u.can_merge && (
                      <Button aria-label={`Merge ${u.name} into someone else`} onClick={() => setDoing({ what: 'merge', user: u })} data-tour="users-merge">
                        Merge…
                      </Button>
                    )}
                  </div>
                )}
                {u.can_suspend && u.suspended_by === 'person' && (
                  <Button aria-label={`Reinstate ${u.name}`} onClick={() => reinstate(u)}>
                    Reinstate
                  </Button>
                )}
              </li>
            ))}
          </ul>
          {found.more && <p className="page__hint">These are the first 50 people. Search to find someone who is not listed.</p>}
        </>
      )}
      {doing?.what === 'suspend' && (
        <Suspend key={doing.user.id} user={doing.user} onClose={() => setDoing(undefined)} onDone={() => done(`${doing.user.name} is suspended and signed out everywhere.`)} />
      )}
      {doing?.what === 'sign-out' && (
        <SignOut key={doing.user.id} person={doing.user} onClose={() => setDoing(undefined)} onDone={() => done(`${doing.user.name} is signed out everywhere.`)} />
      )}
      {doing?.what === 'merge' && <MergeUser key={doing.user.id} user={doing.user} onClose={() => setDoing(undefined)} onDone={done} />}
      {doing?.what === 'unlink' && <UnlinkAccount key={doing.user.id} user={doing.user} onClose={() => setDoing(undefined)} onDone={done} />}
      {doing?.what === 'saved' && <UserDefinitions key={doing.user.id} user={doing.user} onClose={() => setDoing(undefined)} onDone={done} />}
      {doing?.what === 'step-up' && <StepUp open onClose={() => setDoing(undefined)} />}
    </main>
  )
}

/** Suspending locks a person out, so it is confirmed, and the dialog says what it does. */
function Suspend({ user, onClose, onDone }: { user: AdminUser; onClose: () => void; onDone: () => void }) {
  const [busy, setBusy] = useState(false)
  const [failed, setFailed] = useState<string>()
  const [askSignIn, setAskSignIn] = useState(false)

  const suspend = () => {
    setBusy(true)
    setFailed(undefined)
    sendJSON<void>('POST', `/api/admin/users/${user.id}/suspend`).then(onDone, (error: unknown) => {
      setBusy(false)
      const { code, detail } = error instanceof ApiError ? error : new ApiError(0)
      if (code === 'step_up_required') setAskSignIn(true)
      else setFailed(detail || 'Unable to suspend them. Check your connection and try again.')
    })
  }

  if (askSignIn) return <StepUp open onClose={onClose} />
  return (
    <Dialog
      open
      onClose={onClose}
      title={`Suspend ${user.name}?`}
      footer={
        <>
          <Button onClick={onClose}>Keep them active</Button>
          <Button variant="danger" loading={busy} onClick={suspend}>
            Suspend
          </Button>
        </>
      }
    >
      <p>Every session of theirs ends at once, and they cannot sign in until someone reinstates them. Their roles stay as they are.</p>
      {failed && (
        <p className="notice notice--error" role="alert">
          {failed}
        </p>
      )}
    </Dialog>
  )
}
