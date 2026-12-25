import { useEffect, useId, useRef, useState, type FormEvent } from 'react'
import { Link, useNavigate, useOutletContext, useSearchParams } from 'react-router'
import {
  ApiError,
  deleteJSON,
  getJSON,
  post,
  postJSON,
  sendFile,
  sendJSON,
  type AuthProviders,
  type IglooDefinition,
  type EligibleRole,
  type Identity,
  type Me,
  type MyPermissions,
  type ProviderID,
  type SessionInfo,
} from '../api/client'
import { Button, ButtonLink, Dialog, ErrorState, Icon, Select, Skeleton, StatusBadge, TextField, Time } from '../components'
import { Access } from './Access'
import { AdoPush } from './AdoPush'
import { Assistants } from './Assistants'
import { CommandLine } from './CommandLine'
import { DataCredentials } from './DataCredentials'
import { Dotfiles } from './Dotfiles'
import { EditorSettings } from './EditorSettings'
import { MyCrossings } from './MyCrossings'
import { MySecrets } from './MySecrets'
import { NudgeSetting } from './Nudge'
import { SshKeys } from './SshKeys'
import { scopeText } from './assignmentView'
import {
  endedMessage,
  givenTo,
  groupsRefreshed,
  hours,
  inheritedFrom,
  isActivation,
  linkReason,
  permissionCount,
  profileNotice,
  providerName,
  pushNotice,
  roleActivated,
  type Activation,
} from './profileCopy'
import { stepUp } from './roleDraft'
import './shell.css'
import { StepUp } from './StepUp'
import { useLoad } from './useLoad'
import { describeUserAgent } from './userAgent'
import { dateFormat } from '../time'

const dateTime = dateFormat({ dateStyle: 'medium', timeStyle: 'short' })
const dateOnly = dateFormat({ dateStyle: 'medium' })

function When({ at }: { at: string }) {
  return <Time at={at}>{dateTime.format(new Date(at))}</Time>
}

/** Who you are to Iglu, and where you are signed in (spec §4). */
export function Profile() {
  const me = useOutletContext<Me>()
  const navigate = useNavigate()
  const [params] = useSearchParams()
  // Linking, unlinking, the groups check and activating a role load this page again with a result code in the address.
  const [result] = useState(() => ({
    notice: profileNotice(params),
    push: pushNotice(params),
    refreshed: groupsRefreshed(params),
    activated: roleActivated(params),
  }))
  useEffect(() => {
    // The result has been read; a reload or a shared link should not repeat it.
    if (result.notice || result.push || result.refreshed || result.activated) navigate('/profile', { replace: true })
  }, [result, navigate])
  // What was being done here before the person had to sign in again. It can be read once, so the page reads it for all of its sections.
  const [kept] = useState(() => stepUp.take(sessionStorage, '/profile'))
  // Roles count only in a session of the company sign-in. One person at home has no roles, groups or accounts (home spec §44.3).
  const companySession = !me.home && me.auth_provider === me.company_provider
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
          <dd>{me.auth_provider === 'breakglass' ? 'The break-glass account' : providerName[me.auth_provider]}</dd>
        </dl>
        {companySession && <RefreshGroups done={result.refreshed} at={me.company_provider === 'microsoft' ? 'in Microsoft Entra' : `at ${providerName[me.company_provider]}`} />}
      </section>
      {companySession && <EligibleRoles activated={result.activated} kept={kept} />}
      {companySession && <Permissions />}
      {!me.home && <Access />}
      <MySecrets />
      <DataCredentials />
      {!me.home && <MyCrossings />}
      {!me.home && me.auth_provider !== 'breakglass' && <Accounts me={me} notice={result.notice} />}
      {!me.home && me.auth_provider !== 'breakglass' && <AdoPush notice={result.push} />}
      {!me.home && <Sessions />}
      {me.auth_provider !== 'breakglass' && <CommandLine />}
      {me.auth_provider !== 'breakglass' && <Assistants kept={kept} />}
      {me.auth_provider !== 'breakglass' && <SshKeys kept={kept} />}
      {me.auth_provider !== 'breakglass' && <EditorSettings />}
      {me.auth_provider !== 'breakglass' && <Dotfiles />}
      <NudgeSetting />
      <section aria-labelledby="export-heading" data-tour="profile-export">
        <h2 id="export-heading">Your configuration</h2>
        <p className="settings__help">
          Download your igloos’ settings, your new-igloo presets and the projects you own as a signed bundle, to keep or to bring into another Iglu.
          Files and disks are not included.
        </p>
        <div>
          <ButtonLink href="/api/me/export" download data-tour="profile-export-button">
            Export my configuration
          </ButtonLink>
        </div>
        <ImportIglooFile />
      </section>
      <section aria-labelledby="my-data-heading" data-tour="profile-my-data">
        <h2 id="my-data-heading">Your data</h2>
        <p className="settings__help">See what Iglu holds about you, the monitoring on your igloos and how long data is kept, and download it.</p>
        <div>
          <Link to="/my-data" data-tour="profile-my-data-link">
            My data
          </Link>
        </div>
      </section>
    </main>
  )
}

/**
 * "I just activated a role" (spec §4.1): roles held through a group
 * at the company sign-in count once Iglu knows of the membership, which it checks every 15
 * minutes. This checks now. Roles count only in a session of the company
 * sign-in, so only such a session is offered it.
 */
function RefreshGroups({ done, at }: { done: boolean; at: string }) {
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
        Joined a group or activated a role {at}? Iglu checks every 15 minutes. This checks now.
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

const timeOnly = dateFormat({ timeStyle: 'short' })

/** A time today as the time alone; any other day with its date. */
function Until({ at }: { at: string }) {
  const when = new Date(at)
  const today = when.toDateString() === new Date().toDateString()
  return <Time at={at}>{(today ? timeOnly : dateTime).format(when)}</Time>
}

/**
 * What you can do in the admin area, as a tree: category, permission, and
 * the role each one comes from (spec §4.1, "Explanations"). Most people hold
 * nothing, so the section appears only for someone who does, or whose roles
 * the admin account rule switched off. Roles count only in a session
 * of the company sign-in, so only such a session asks.
 */
function Permissions() {
  const list = useLoad(() => getJSON<MyPermissions>('/api/me/permissions'))
  if (list.status === 'loading') return null
  // The Shell sends a signed-out person to sign in.
  if (list.status === 'error' && list.error.status === 401) return null
  if (list.status === 'ready' && list.data.categories.length === 0 && !list.data.note) return null
  return (
    <section aria-labelledby="permissions-heading" data-tour="profile-permissions">
      <h2 id="permissions-heading">What you can do</h2>
      {list.status === 'error' ? (
        <ErrorState title="Can’t load what you can do" onRetry={list.retry}>
          Check your connection and try again.
        </ErrorState>
      ) : (
        <>
          {list.data.note ? (
            <p className="notice">{list.data.note}</p>
          ) : (
            <p className="page__hint">The admin permissions you hold, and the role each one comes from.</p>
          )}
          <div>
            {list.data.categories.map((category) => (
              <details key={category.name} className="tree">
                <summary>
                  <Icon name="chevron" className="tree__chevron" />
                  <span className="tree__name">{category.name}</span>
                  <span className="rows__source">{permissionCount(category.permissions.length)}</span>
                </summary>
                <ul className="rows" aria-label={`${category.name} permissions`}>
                  {category.permissions.map((p) => (
                    <li key={p.name}>
                      <div>
                        <code>{p.name}</code> <span className="rows__source">{p.description}</span>
                      </div>
                      {p.held.map((way) => (
                        <div key={way.how} className="rows__meta">
                          <span>
                            Role {way.role}
                            {inheritedFrom(way).length > 0 && `, inherited from ${inheritedFrom(way).join(', ')}`}
                          </span>
                          <span>{givenTo(way)}</span>
                          <span>{scopeText(way.scope)}</span>
                        </div>
                      ))}
                    </li>
                  ))}
                </ul>
              </details>
            ))}
          </div>
        </>
      )}
    </section>
  )
}

/**
 * Roles you can activate (spec §4.1, eligible assignments): just-in-time
 * roles that are off until you need them. Most people have none, so the
 * section appears only for someone who does. Roles count only in a
 * session of the company sign-in, so only such a session asks.
 */
function EligibleRoles({ activated, kept }: { activated: boolean; kept: unknown }) {
  const list = useLoad(() => getJSON<{ roles: EligibleRole[] }>('/api/me/role-activations'))
  // An activation kept across a sign-in for step-up comes back once.
  const [asking, setAsking] = useState<Activation | undefined>(isActivation(kept) ? kept : undefined)
  const [restored] = useState(asking !== undefined)

  if (list.status === 'loading') return null
  if (list.status === 'error') {
    // The Shell sends a signed-out person to sign in.
    if (list.error.status === 401) return null
    return (
      <section aria-labelledby="eligible-heading">
        <h2 id="eligible-heading">Roles you can activate</h2>
        <ErrorState title="Can’t load the roles you can activate" onRetry={list.retry}>
          Check your connection and try again.
        </ErrorState>
      </section>
    )
  }
  const roles = list.data.roles
  if (roles.length === 0) return null
  const role = asking && roles.find((r) => r.assignment_id === asking.assignmentId && !r.active_until)
  return (
    <section aria-labelledby="eligible-heading" data-tour="profile-eligible-roles">
      <h2 id="eligible-heading">Roles you can activate</h2>
      <p className="page__hint">Roles you hold just in time. Activate one when you need it. It ends by itself.</p>
      {activated && (
        <p className="notice" role="status">
          The role is active. What it lets you do is available now.
        </p>
      )}
      <ul className="rows" aria-labelledby="eligible-heading">
        {roles.map((r) => (
          <li key={r.assignment_id} className="rows__split">
            <div>
              <div className="rows__title">
                <code>{r.role.name}</code>
                {r.active_until && <StatusBadge tone="running">Active</StatusBadge>}
              </div>
              <div className="rows__meta">
                <span>{scopeText(r.scope)}</span>
                {r.active_until ? (
                  <span>
                    Active until <Until at={r.active_until} />
                  </span>
                ) : (
                  <span>Up to {hours(r.max_hours)} at a time</span>
                )}
              </div>
            </div>
            {!r.active_until && (
              <Button aria-label={`Activate ${r.role.name}`} onClick={() => setAsking({ assignmentId: r.assignment_id, reason: '', hours: r.max_hours })}>
                Activate
              </Button>
            )}
          </li>
        ))}
      </ul>
      {asking && role && <Activate key={role.assignment_id} role={role} start={asking} restored={restored} onClose={() => setAsking(undefined)} />}
    </section>
  )
}

/** Activating asks why and for how long (spec §4.1: "with a reason"). */
function Activate({ role, start, restored, onClose }: { role: EligibleRole; start: Activation; restored: boolean; onClose: () => void }) {
  const formId = useId()
  const [draft, setDraft] = useState<Activation>({ ...start, hours: Math.min(Math.max(start.hours, 1), role.max_hours) })
  const [asked, setAsked] = useState(false) // Activate was pressed: say what is missing
  const [busy, setBusy] = useState(false)
  const [failed, setFailed] = useState<string>()
  const [askSignIn, setAskSignIn] = useState(false)
  const reason = draft.reason.trim()

  const activate = (event: FormEvent) => {
    event.preventDefault()
    setAsked(true)
    setFailed(undefined)
    if (!reason) return
    setBusy(true)
    sendJSON<EligibleRole>('POST', '/api/me/role-activations', { assignment_id: role.assignment_id, reason, hours: draft.hours }).then(
      // A full load: the top bar and every page read what you may do.
      () => window.location.assign('/profile?role=activated'),
      (error: unknown) => {
        setBusy(false)
        const { code, detail } = error instanceof ApiError ? error : new ApiError(0)
        if (code === 'step_up_required') setAskSignIn(true)
        else setFailed(detail || 'Unable to activate the role. Check your connection and try again.')
      },
    )
  }

  if (askSignIn) return <StepUp open onClose={onClose} draft={draft} />
  return (
    <Dialog
      open
      onClose={onClose}
      title={`Activate ${role.role.name}?`}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button type="submit" form={formId} variant="primary" loading={busy} data-tour="activate-role-confirm">
            Activate role
          </Button>
        </>
      }
    >
      {restored && (
        <p className="notice" role="status">
          You’re signed in again. Activate the role to finish.
        </p>
      )}
      <form id={formId} className="page__form" onSubmit={activate} noValidate>
        <TextField
          label="Reason"
          help="Why you need the role now. It is kept with the activation."
          error={asked && !reason ? 'Enter a reason.' : undefined}
          value={draft.reason}
          onChange={(e) => setDraft((d) => ({ ...d, reason: e.target.value }))}
          maxLength={500}
          required
        />
        <Select label="For how long" help="The role ends by itself after this time." value={draft.hours} onChange={(e) => setDraft((d) => ({ ...d, hours: Number(e.target.value) }))}>
          {Array.from({ length: role.max_hours }, (_, i) => i + 1).map((n) => (
            <option key={n} value={n}>
              {hours(n)}
            </option>
          ))}
        </Select>
      </form>
      {failed && (
        <p className="notice notice--error" role="alert">
          {failed}
        </p>
      )}
    </Dialog>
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
  const [askSignIn, setAskSignIn] = useState(false)

  const link = (provider: ProviderID) => {
    setLinking(provider)
    setLinkFailed(undefined)
    postJSON<{ location: string }>(`/api/me/link/${provider}`).then(
      ({ location }) => window.location.assign(location),
      (error) => {
        setLinking(undefined)
        if (error instanceof ApiError && error.code === 'step_up_required') return setAskSignIn(true)
        setLinkFailed(
          error instanceof ApiError && error.status === 429
            ? 'Too many attempts. Wait a minute and try again.'
            : `Unable to start linking ${providerName[provider]}. Check your connection and try again.`,
        )
      },
    )
  }

  const buttons = providers.status === 'ready' ? providers.data.providers : []
  const linkOnly = providers.status === 'ready' ? providers.data.link_only : []
  const among = (list: { id: ProviderID }[], id: ProviderID) => list.some((p) => p.id === id)
  // The company account shows who works here, so an admin unlinks that one; and another way in has to stay.
  const canUnlink = (identity: Identity) =>
    identity.provider !== me.company_provider && me.identities.some((other) => other.provider !== identity.provider && other.active && among(buttons, other.provider))
  const offered = [...buttons, ...linkOnly].filter((p) => !me.identities.some((i) => i.provider === p.id))
  return (
    <section aria-labelledby="accounts-heading" data-tour="profile-accounts">
      <h2 id="accounts-heading">Linked accounts</h2>
      <p className="page__hint">Your accounts at the sign-in providers. Iglu never links accounts on its own, even when they share an email address.</p>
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
                {identity.subject && (
                  <span className="rows__long" data-tour="account-subject">
                    Subject ID <code>{identity.subject}</code>
                  </span>
                )}
                <span>
                  Linked <Time at={identity.linked_at}>{dateOnly.format(new Date(identity.linked_at))}</Time>
                </span>
                {identity.provider === me.company_provider && me.identities.length > 1 && <span>Only an admin can unlink it</span>}
                {among(linkOnly, identity.provider) && <span>Not for signing in</span>}
              </div>
            </div>
            {canUnlink(identity) && (
              <Button onClick={() => setUnlinking(identity)} data-tour={`unlink-${identity.provider}-button`}>
                Unlink {providerName[identity.provider]}
              </Button>
            )}
            {/* The firm changed to another provider: the account there takes this one's place. */}
            {identity.provider === 'oidc' && !identity.active && among([...buttons, ...linkOnly], 'oidc') && (
              <Button onClick={() => link('oidc')} loading={linking === 'oidc'} data-tour="link-oidc-button">
                Link {providerName.oidc} again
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
      <UnlinkDialog identity={unlinking} current={unlinking?.provider === me.auth_provider} onClose={() => setUnlinking(undefined)} onStepUp={() => setAskSignIn(true)} />
      <StepUp open={askSignIn} onClose={() => setAskSignIn(false)} />
    </section>
  )
}

function UnlinkDialog({ identity, current, onClose, onStepUp }: { identity?: Identity; current: boolean; onClose: () => void; onStepUp: () => void }) {
  const [state, setState] = useState<'idle' | 'working'>('idle')
  const [failed, setFailed] = useState<string>()
  // Keep the last account while the dialog closes, so its text does not vanish first.
  const [shown, setShown] = useState(identity)
  useEffect(() => {
    if (identity) {
      setShown(identity)
      setState('idle')
      setFailed(undefined)
    }
  }, [identity])
  if (!shown) return null
  const name = providerName[shown.provider]

  const unlink = () => {
    setState('working')
    setFailed(undefined)
    deleteJSON<{ signed_out: boolean }>(`/api/me/identities/${shown.provider}`).then(
      // A full load either way: the top bar and this page both read who you are.
      ({ signed_out }) => window.location.assign(signed_out ? '/sign-in' : `/profile?unlinked=${shown.provider}`),
      (error: unknown) => {
        setState('idle')
        if (error instanceof ApiError && error.code === 'step_up_required') {
          onClose()
          return onStepUp()
        }
        setFailed((error instanceof ApiError && error.detail) || `Unable to unlink ${name}. Check your connection and try again.`)
      },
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
      {failed && (
        <p className="notice notice--error" role="alert">
          {failed}
        </p>
      )}
    </Dialog>
  )
}

type Outcome = { status: 'idle' } | { status: 'working' } | { status: 'done'; ended: number } | { status: 'failed' }

export function Sessions({ home = false }: { home?: boolean }) {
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
        <h2 id="sessions-heading">{home ? 'Devices' : 'Sessions'}</h2>
        {(others > 0 || outcome.status === 'working') && (
          <Button onClick={signOutOthers} loading={outcome.status === 'working'} data-tour="sign-out-others-button">
            {home ? 'Forget the other devices' : 'Sign out other sessions'}
          </Button>
        )}
      </div>
      <p className="page__hint">
        {home
          ? 'Each browser that entered your passcode. Iglu forgets one that was not used for 180 days.'
          : 'Each browser where you’re signed in to Iglu. A session ends on its own when it expires or goes unused.'}
      </p>
      {outcome.status === 'done' && (
        <p className="notice" role="status" tabIndex={-1} ref={result}>
          {home ? 'The other devices are forgotten. They have to enter the passcode to get back in.' : endedMessage(outcome.ended)}
        </p>
      )}
      {outcome.status === 'failed' && (
        <p className="notice notice--error" role="alert">
          Unable to sign out the other {home ? 'devices' : 'sessions'}. Check your connection and try again.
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
                  {session.current && <StatusBadge tone="info">{home ? 'This device' : 'This session'}</StatusBadge>}
                </div>
                <div className="rows__meta">
                  {!home && <span>{providerName[session.auth_provider]}</span>}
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
          {others === 0 && outcome.status === 'idle' && <p className="notice">{home ? 'No other device is signed in.' : 'You’re not signed in anywhere else.'}</p>}
        </>
      )}
    </section>
  )
}

/** Turns an igloo file someone exported back into a saved definition of the signed-in person's (spec §13.4). */
function ImportIglooFile() {
  const [busy, setBusy] = useState(false)
  const [saved, setSaved] = useState<IglooDefinition>()
  const [error, setError] = useState('')
  return (
    <div data-tour="profile-import-igloo">
      <TextField
        label="Import an igloo file"
        type="file"
        accept=".yaml,.yml,.json"
        help="An igloo’s exported settings. It is kept as a saved definition on your Dashboard; nothing is built until you provision it."
        disabled={busy}
        onChange={(e) => {
          const file = e.target.files?.[0]
          if (!file) return
          setBusy(true)
          setSaved(undefined)
          setError('')
          sendFile<IglooDefinition>('/api/igloos/import-settings', file, 'application/yaml').then(
            (d) => {
              setBusy(false)
              setSaved(d)
            },
            (err: unknown) => {
              setBusy(false)
              setError(err instanceof ApiError && err.detail ? err.detail : 'Unable to read the file. Check your connection and try again.')
            },
          )
        }}
      />
      {saved && (
        <p className="notice" role="status">
          Saved {saved.name} as a definition. <Link to="/">Provision it from your Dashboard</Link>.
        </p>
      )}
      {error && (
        <p className="notice notice--error" role="alert">
          {error}
        </p>
      )}
    </div>
  )
}
