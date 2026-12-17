import { useEffect, useRef, useState } from 'react'
import { useNavigate, useOutletContext } from 'react-router'
import { deleteJSON, getJSON, type Me, type SessionInfo } from '../api/client'
import { Button, ErrorState, Skeleton, StatusBadge } from '../components'
import { endedMessage, providerName } from './profileCopy'
import './shell.css'
import { useLoad } from './useLoad'
import { describeUserAgent } from './userAgent'

const dateTime = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' })

function When({ at }: { at: string }) {
  return <time dateTime={at}>{dateTime.format(new Date(at))}</time>
}

/** Who you are to Iglu, and where you are signed in (spec §4). */
export function Profile() {
  const me = useOutletContext<Me>()
  return (
    <main className="page">
      <h1>Profile</h1>
      <section aria-labelledby="account-heading" data-tour="profile-account">
        <h2 id="account-heading">Account</h2>
        <dl className="facts">
          <dt>Name</dt>
          <dd>{me.display_name}</dd>
          {me.email && (
            <>
              <dt>Email</dt>
              <dd>{me.email}</dd>
            </>
          )}
          <dt>Signed in with</dt>
          <dd>{providerName[me.auth_provider]}</dd>
        </dl>
      </section>
      <Sessions />
    </main>
  )
}

type Outcome = { status: 'idle' } | { status: 'working' } | { status: 'done'; ended: number } | { status: 'failed' }

function Sessions() {
  const navigate = useNavigate()
  const list = useLoad(() => getJSON<{ sessions: SessionInfo[] }>('/api/me/sessions'))
  const [outcome, setOutcome] = useState<Outcome>({ status: 'idle' })
  const signedOut = list.status === 'error' && list.error.status === 401
  useEffect(() => {
    if (signedOut) navigate('/sign-in', { replace: true })
  }, [signedOut, navigate])

  // The button goes once the others are signed out, so focus moves to the
  // result instead of being lost.
  const result = useRef<HTMLParagraphElement>(null)
  useEffect(() => {
    if (outcome.status === 'done') result.current?.focus()
  }, [outcome.status])

  const signOutOthers = () => {
    setOutcome({ status: 'working' })
    deleteJSON<{ ended: number }>('/api/me/sessions').then(
      ({ ended }) => setOutcome({ status: 'done', ended }),
      () => setOutcome({ status: 'failed' }),
    )
  }

  // Once the others are signed out only this session is left; no need to ask again.
  const sessions = list.status !== 'ready' ? [] : outcome.status === 'done' ? list.data.sessions.filter((s) => s.current) : list.data.sessions
  const others = sessions.filter((s) => !s.current).length
  return (
    <section aria-labelledby="sessions-heading" data-tour="profile-sessions">
      <div className="page__section-header">
        <h2 id="sessions-heading">Sessions</h2>
        {(others > 0 || outcome.status === 'working') && (
          <Button onClick={signOutOthers} loading={outcome.status === 'working'} data-tour="sign-out-others-button">
            Sign out other sessions
          </Button>
        )}
      </div>
      <p className="page__hint">Each browser where you’re signed in to Iglu. A session ends on its own when it expires or goes unused.</p>
      {outcome.status === 'done' && (
        <p className="notice" role="status" tabIndex={-1} ref={result}>
          {endedMessage(outcome.ended)}
        </p>
      )}
      {outcome.status === 'failed' && (
        <p className="notice notice--error" role="alert">
          Unable to sign out the other sessions. Check your connection and try again.
        </p>
      )}
      {list.status === 'loading' && <Skeleton label="Loading your sessions" />}
      {list.status === 'error' && !signedOut && (
        <ErrorState title="Can’t load your sessions" onRetry={list.retry}>
          Check your connection and try again.
        </ErrorState>
      )}
      {list.status === 'ready' && (
        <>
          <ul className="rows" aria-labelledby="sessions-heading">
            {sessions.map((session, i) => (
              // Sessions have no public ID; the list is replaced whole on each load.
              <li key={i}>
                <div className="rows__title">
                  {describeUserAgent(session.user_agent)}
                  {session.current && <StatusBadge tone="info">This session</StatusBadge>}
                </div>
                <div className="rows__meta">
                  <span>{providerName[session.auth_provider]}</span>
                  {session.ip && <span>{session.ip}</span>}
                  <span>
                    Signed in <When at={session.signed_in_at} />
                  </span>
                  <span>
                    Last active <When at={session.last_active_at} />
                  </span>
                </div>
              </li>
            ))}
          </ul>
          {others === 0 && outcome.status === 'idle' && <p className="notice">You’re not signed in anywhere else.</p>}
        </>
      )}
    </section>
  )
}
