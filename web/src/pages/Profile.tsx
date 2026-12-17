import { useEffect, useId, useRef, useState } from 'react'
import { useNavigate, useOutletContext, useSearchParams } from 'react-router'
import { ApiError, deleteJSON, getJSON, post, postJSON, type AuthProviders, type Identity, type Me, type ProviderID, type SessionInfo } from '../api/client'
import { Button, Dialog, ErrorState, Skeleton, StatusBadge } from '../components'
import { endedMessage, groupsRefreshed, linkReason, profileNotice, providerName } from './profileCopy'
import './shell.css'
import { useLoad } from './useLoad'
import { describeUserAgent } from './userAgent'

const dateTime = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' })
const dateOnly = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium' })

function When({ at }: { at: string }) {
  return <time dateTime={at}>{dateTime.format(new Date(at))}</time>
}

/** Who you are to Iglu, and where you are signed in (spec §4). */
export function Profile() {
  const me = useOutletContext<Me>()
  const navigate = useNavigate()
  const [params] = useSearchParams()
  // Linking, unlinking and the groups check load this page again with a result code in the address.
  const [result] = useState(() => ({ notice: profileNotice(params), refreshed: groupsRefreshed(params) }))
  useEffect(() => {
    // The result has been read; a reload or a shared link should not repeat it.
    if (result.notice || result.refreshed) navigate('/profile', { replace: true })
  }, [result, navigate])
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
        {me.auth_provider === 'microsoft' && <RefreshGroups done={result.refreshed} />}
      </section>
      <Accounts me={me} notice={result.notice} />
      <Sessions />
    </main>
  )
}

/**
 * "I just activated a role" (spec §4.1): roles held through a Microsoft Entra
 * group count once Iglu knows of the membership, which it checks every 15
 * minutes. This checks now. Roles count only in a Microsoft session, so only
 * such a session is offered it.
 */
function RefreshGroups({ done }: { done: boolean }) {
  const navigate = useNavigate()
  const hintId = useId()
  const [state, setState] = useState<{ working: boolean; failed?: string }>({ working: false })

  const refresh = () => {
    setState({ working: true })
    post('/api/me/groups/refresh').then(
      // A full load: the top bar and every page read what you may do.
      () => window.location.assign('/profile?groups=refreshed'),
      (error: unknown) => {
        const { status, detail } = error instanceof ApiError ? error : new ApiError(0)
        if (status === 401) navigate('/sign-in', { replace: true })
        else
          setState({
            working: false,
            failed:
              status === 429
                ? 'Too many attempts. Wait a minute and try again.'
                : ((status === 409 || status === 502) && detail) || 'Unable to check your groups. Check your connection and try again.',
          })
      },
    )
  }

  return (
    <>
      <div className="page__actions">
        <Button onClick={refresh} loading={state.working} aria-describedby={hintId} data-tour="refresh-groups-button">
          I just activated a role
        </Button>
      </div>
      <p id={hintId} className="page__hint">
        Joined a group or activated a role in Microsoft Entra? Iglu checks every 15 minutes. This checks now.
      </p>
      {done && !state.failed && (
        <p className="notice" role="status">
          Your groups are up to date. Roles you hold through them count now.
        </p>
      )}
      {state.failed && (
        <p className="notice notice--error" role="alert">
          {state.failed}
        </p>
      )}
    </>
  )
}

/**
 * The provider accounts this person signs in with. Linking goes to the
 * provider and comes back to this page with a result code in the address;
 * unlinking reloads the page the same way, so both report in one place.
 */
function Accounts({ me, notice }: { me: Me; notice: ReturnType<typeof profileNotice> }) {
  const providers = useLoad(() => getJSON<AuthProviders>('/auth/providers'))
  const [linkFailed, setLinkFailed] = useState<string>()
  const [linking, setLinking] = useState<ProviderID>()
  const [unlinking, setUnlinking] = useState<Identity>()

  const link = (provider: ProviderID) => {
    setLinking(provider)
    setLinkFailed(undefined)
    postJSON<{ location: string }>(`/api/me/link/${provider}`).then(
      ({ location }) => window.location.assign(location),
      (error) => {
        setLinking(undefined)
        setLinkFailed(
          error instanceof ApiError && error.status === 429
            ? 'Too many attempts. Wait a minute and try again.'
            : `Unable to start linking ${providerName[provider]}. Check your connection and try again.`,
        )
      },
    )
  }

  const canUnlink = (identity: Identity) => me.identities.some((other) => other.provider !== identity.provider && other.active)
  const offered = providers.status === 'ready' ? providers.data.providers.filter((p) => !me.identities.some((i) => i.provider === p.id)) : []
  return (
    <section aria-labelledby="accounts-heading" data-tour="profile-accounts">
      <h2 id="accounts-heading">Linked accounts</h2>
      <p className="page__hint">The accounts you can sign in with. Iglu never links accounts on its own, even when they share an email address.</p>
      {notice && (
        <p className={notice.tone === 'error' ? 'notice notice--error' : 'notice'} role={notice.tone === 'error' ? 'alert' : 'status'}>
          {notice.text}
        </p>
      )}
      {linkFailed && (
        <p className="notice notice--error" role="alert">
          {linkFailed}
        </p>
      )}
      <ul className="rows" aria-labelledby="accounts-heading">
        {me.identities.map((identity) => (
          <li key={identity.provider} className="rows__split">
            <div>
              <div className="rows__title">
                {providerName[identity.provider]}
                {!identity.active && <StatusBadge tone="danger">Sign-in disabled</StatusBadge>}
              </div>
              <div className="rows__meta">
                <span>{identity.login}</span>
                <span>
                  Linked <time dateTime={identity.linked_at}>{dateOnly.format(new Date(identity.linked_at))}</time>
                </span>
              </div>
            </div>
            {canUnlink(identity) && (
              <Button onClick={() => setUnlinking(identity)} data-tour={`unlink-${identity.provider}-button`}>
                Unlink {providerName[identity.provider]}
              </Button>
            )}
          </li>
        ))}
        {offered.map((p) => (
          <li key={p.id} className="rows__split">
            <div>
              <div className="rows__title">{providerName[p.id]}</div>
              <div className="rows__meta">
                <span>Not linked. {linkReason[p.id]}</span>
              </div>
            </div>
            <Button onClick={() => link(p.id)} loading={linking === p.id} data-tour={`link-${p.id}-button`}>
              Link {providerName[p.id]}
            </Button>
          </li>
        ))}
      </ul>
      {providers.status === 'loading' && <Skeleton label="Loading the accounts you can link" lines={1} />}
      {providers.status === 'error' && (
        <ErrorState title="Can’t load the accounts you can link" onRetry={providers.retry}>
          Check your connection and try again.
        </ErrorState>
      )}
      {me.identities.length === 1 && <p className="notice">This is the only account you can sign in with, so it can’t be unlinked.</p>}
      <UnlinkDialog identity={unlinking} current={unlinking?.provider === me.auth_provider} onClose={() => setUnlinking(undefined)} />
    </section>
  )
}

function UnlinkDialog({ identity, current, onClose }: { identity?: Identity; current: boolean; onClose: () => void }) {
  const [state, setState] = useState<'idle' | 'working' | 'failed'>('idle')
  // Keep the last account while the dialog closes, so its text does not vanish first.
  const [shown, setShown] = useState(identity)
  useEffect(() => {
    if (identity) {
      setShown(identity)
      setState('idle')
    }
  }, [identity])
  if (!shown) return null
  const name = providerName[shown.provider]

  const unlink = () => {
    setState('working')
    deleteJSON<{ signed_out: boolean }>(`/api/me/identities/${shown.provider}`).then(
      // A full load either way: the top bar and this page both read who you are.
      ({ signed_out }) => window.location.assign(signed_out ? '/sign-in' : `/profile?unlinked=${shown.provider}`),
      () => setState('failed'),
    )
  }

  return (
    <Dialog
      open={identity !== undefined}
      onClose={onClose}
      title={`Unlink ${name}?`}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="danger" onClick={unlink} loading={state === 'working'} data-tour="confirm-unlink-button">
            Unlink {name}
          </Button>
        </>
      }
    >
      <p>
        You’ll no longer be able to sign in to Iglu with {shown.login}, and sessions signed in with {name} will end.
        {current && ' That includes this one, so you’ll be signed out.'}
      </p>
      {state === 'failed' && (
        <p className="notice notice--error" role="alert">
          Unable to unlink {name}. Check your connection and try again.
        </p>
      )}
    </Dialog>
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
