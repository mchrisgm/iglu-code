import { FirstDayPreview } from './FirstDay'
import { Fragment, useState, type FormEvent } from 'react'
import { Link, useNavigate, useOutletContext, useParams } from 'react-router'
import { ApiError, getJSON, sendJSON, type Group, type Me, type PendingUser, type Role } from '../api/client'
import { copyText } from '../clipboard'
import { Button, Checkbox, EmptyState, ErrorState, Select, Skeleton, StatusBadge, TextField } from '../components'
import { scopeText } from './assignmentView'
import { ScopeGroups } from './GiveRole'
import { ExportLinks } from './History'
import { ImportInvitations } from './PendingImport'
import { dayText, directoryBadge, flaggedText, inviteBodyOf, personaText, inviteDraftOf, statusText, type InviteDraft } from './pendingView'
import './shell.css'
import { StepUp } from './StepUp'
import { useLoad } from './useLoad'
import { timeZone } from '../time'

const path = '/api/admin/pending-users'
const when = (iso: string) => new Date(iso).toLocaleString(undefined, { timeZone: timeZone(), dateStyle: 'medium', timeStyle: 'short' })
const back = (
  <Link to="/admin/users/pending" className="page__back">
    All invitations
  </Link>
)
const noAccess = <ErrorState title="You don’t have access to invitations">Setting people up before they sign in needs the users.preprovision permission.</ErrorState>

/** Admin → Users → Invitations: people set up before their first sign-in (spec §4.2). */
export function PendingUsers() {
  const [importing, setImporting] = useState(false)
  const [done, setDone] = useState<string>()
  const loaded = useLoad(() => getJSON<{ pending_users: PendingUser[] }>(path))
  return (
    <main className="page">
      <Link to="/admin/users" className="page__back">
        All users
      </Link>
      <div className="page__section-header">
        <h1>Invitations</h1>
        <div className="page__actions">
          <Button onClick={() => setImporting(true)} data-tour="pending-import">
            Import CSV
          </Button>
          <Link to="/admin/users/pending/new" className="btn btn--primary" data-tour="pending-new">
            Invite someone
          </Link>
        </div>
      </div>
      <p className="page__hint">People set up by email before they first sign in. Their groups and roles are waiting for them, and their first sign-in claims the invitation.</p>
      {done && (
        <p className="notice" role="status">
          {done}
        </p>
      )}
      {importing && (
        <ImportInvitations
          onClose={() => setImporting(false)}
          onInvited={(text) => {
            setImporting(false)
            setDone(text)
            loaded.retry()
          }}
        />
      )}
      {loaded.status === 'loading' && <Skeleton label="Loading invitations" lines={6} />}
      {loaded.status === 'error' &&
        (loaded.error.status === 403 ? (
          noAccess
        ) : (
          <ErrorState title="Unable to load invitations" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        ))}
      {loaded.status === 'ready' &&
        (loaded.data.pending_users.length === 0 ? (
          <EmptyState title="Nobody invited yet">Invite a joiner by email so their access is ready on their first day.</EmptyState>
        ) : (
          <ul className="rows" aria-label="Invitations" data-tour="pending-list">
            {loaded.data.pending_users.map((p) => {
              const badge = directoryBadge(p)
              return (
                <li key={p.id}>
                  <div className="rows__title">
                    <Link to={`/admin/users/pending/${p.id}`} className="rows__wrap">
                      {p.email}
                    </Link>
                    <StatusBadge tone={p.status === 'pending' ? 'running' : 'neutral'}>{statusText[p.status]}</StatusBadge>
                  </div>
                  <div className="rows__meta">
                    {p.status === 'pending' && <StatusBadge tone={badge.tone}>{badge.text}</StatusBadge>}
                    {p.flagged && <StatusBadge tone="danger">{flaggedText}</StatusBadge>}
                    <span>{p.groups.length === 0 ? 'No groups' : p.groups.map((g) => g.group_name).join(', ')}</span>
                    {p.roles.length > 0 && <span>Roles: {p.roles.map((r) => r.role_name).join(', ')}</span>}
                    {p.active_from && <span>Starts {dayText(p.active_from)}</span>}
                    <span>
                      Invited by {p.invited_by_name || 'someone who has left'} on {when(p.created_at)}
                    </span>
                    {p.last_lookup_at && <span>Last looked up {when(p.last_lookup_at)}</span>}
                  </div>
                </li>
              )
            })}
          </ul>
        ))}
    </main>
  )
}

/** Admin → Users → Invitations → one invitation, or a new one. */
export function PendingUserPage() {
  const { id = 'new' } = useParams()
  return <PendingView key={id} id={id} />
}

type Choices = { groups: Group[]; roles: Role[] }

function PendingView({ id }: { id: string }) {
  const me = useOutletContext<Me>()
  // Kept here: saving loads the invitation again, which starts its view afresh.
  const [notice, setNotice] = useState<string>()
  const loaded = useLoad(() =>
    Promise.all([
      id === 'new' ? Promise.resolve(undefined) : getJSON<PendingUser>(`${path}/${encodeURIComponent(id)}`),
      getJSON<{ groups: Group[] }>('/api/admin/groups').then((r) => r.groups.filter((g) => !g.builtin)),
      me.permissions.includes('roles.read') ? getJSON<{ roles: Role[] }>('/api/admin/roles').then((r) => r.roles) : Promise.resolve([] as Role[]),
    ]),
  )
  if (loaded.status !== 'ready') {
    return (
      <main className="page">
        {back}
        {loaded.status === 'loading' ? (
          <Skeleton label="Loading the invitation" lines={8} />
        ) : loaded.error.status === 404 ? (
          <ErrorState title="No such invitation">Check the address.</ErrorState>
        ) : loaded.error.status === 403 ? (
          noAccess
        ) : (
          <ErrorState title="Unable to load the invitation" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        )}
      </main>
    )
  }
  const [invite, groups, roles] = loaded.data
  return <Invitation invite={invite} choices={{ groups, roles }} onSaved={loaded.retry} notice={notice} setNotice={setNotice} />
}

function Invitation({ invite, choices, onSaved, notice, setNotice }: { invite?: PendingUser; choices: Choices; onSaved: () => void; notice?: string; setNotice: (text?: string) => void }) {
  const me = useOutletContext<Me>()
  const navigate = useNavigate()
  const [draft, setDraft] = useState<InviteDraft | undefined>(() => (invite ? undefined : inviteDraftOf()))
  const [busy, setBusy] = useState(false)
  const [previewing, setPreviewing] = useState(false)
  const [error, setError] = useState<ApiError>()
  const [askSignIn, setAskSignIn] = useState(false)
  const failed = (e: unknown) => {
    setBusy(false)
    const failure = e instanceof ApiError ? e : new ApiError(0)
    if (failure.code === 'step_up_required') setAskSignIn(true)
    else if (failure.code === 'change_proposed') {
      setDraft(undefined)
      setNotice('Sent for approval: invitations that give roles need a second person. It is made when they approve it.')
    } else setError(failure)
  }
  const save = () => {
    if (!draft) return
    setBusy(true)
    setError(undefined)
    setNotice(undefined)
    const body = inviteBodyOf(draft)
    const request = invite ? sendJSON<PendingUser>('PATCH', `${path}/${invite.id}`, { ...body, version: invite.version }) : sendJSON<PendingUser>('POST', path, body)
    request.then((saved) => {
      setBusy(false)
      if (!invite) return navigate(`/admin/users/pending/${saved.id}`, { replace: true })
      setDraft(undefined)
      onSaved()
    }, failed)
  }
  const act = (what: 'lookup' | 'revoke') => {
    if (!invite) return
    setBusy(true)
    setError(undefined)
    const request = what === 'lookup' ? sendJSON<PendingUser>('POST', `${path}/${invite.id}/lookup`) : sendJSON<void>('DELETE', `${path}/${invite.id}`)
    request.then(() => {
      setBusy(false)
      setNotice(what === 'lookup' ? 'Looked up again.' : 'Revoked. The person can no longer claim this invitation.')
      onSaved()
    }, failed)
  }
  const message = invite?.invite_message ?? ''
  const copy = () => {
    copyText(message).then(
      () => setNotice('Invite message copied.'),
      () => setNotice('Unable to copy. Select the message below and copy it yourself.'),
    )
  }
  const field = typeof error?.details.field === 'string' ? error.details.field : ''
  const fieldError = (name: string) => (field === name ? error?.detail : undefined)
  const edit = (patch: Partial<InviteDraft>) => {
    if (draft) setDraft({ ...draft, ...patch })
    if (field) setError(undefined)
  }
  const open = invite?.status === 'pending'
  const names = new Map(choices.groups.map((g) => [g.id, g.name]))
  const badge = invite && directoryBadge(invite)
  return (
    <main className="page">
      {back}
      <div className="page__section-header">
        <h1 className="rows__wrap">{invite ? invite.email : 'Invite someone'}</h1>
        {invite && open && !draft && (
          <div className="page__actions">
            <Button onClick={copy} data-tour="pending-copy">
              Copy invite message
            </Button>
            {invite.can_change && (
              <Button onClick={() => setDraft(inviteDraftOf(invite))} data-tour="pending-edit">
                Edit
              </Button>
            )}
          </div>
        )}
      </div>
      {invite && me.permissions.includes('config.export') && <ExportLinks kind="pending-users" id={invite.id} />}
      {notice && (
        <p className="notice" role="status">
          {notice}
        </p>
      )}
      {draft ? (
        <div className="page__form" data-tour="pending-form">
          {!invite && (
            <TextField
              label="Email"
              type="email"
              value={draft.email}
              maxLength={254}
              autoComplete="off"
              help="Their firm address. Iglu looks it up in the directory when you save."
              onChange={(e) => edit({ email: e.target.value })}
              error={fieldError('email')}
              required
            />
          )}
          <TextField
            label="GitHub login"
            value={draft.githubLogin}
            maxLength={39}
            spellCheck={false}
            help="Only for people who sign in with GitHub, such as contractors."
            onChange={(e) => edit({ githubLogin: e.target.value })}
            error={fieldError('github_login')}
          />
          <Select label="What they will mostly do" value={draft.persona} onChange={(e) => edit({ persona: e.target.value })} help="Skips that question on their first sign-in." error={fieldError('persona')}>
            <option value="">Let them choose</option>
            <option value="developer">{personaText.developer}</option>
            <option value="analyst">{personaText.analyst}</option>
            <option value="other">{personaText.other}</option>
          </Select>
          <fieldset className="checks" data-tour="pending-groups">
            <legend>Groups</legend>
            {choices.groups.length === 0 ? (
              <p className="field__help">You look after no groups.</p>
            ) : (
              choices.groups.map((g) => {
                const chosen = draft.groups.find((m) => m.group_id === g.id)
                return (
                  <Fragment key={g.id}>
                    <Checkbox
                      label={g.name}
                      checked={!!chosen}
                      onChange={(e) => edit({ groups: e.target.checked ? [...draft.groups, { group_id: g.id }] : draft.groups.filter((m) => m.group_id !== g.id) })}
                    />
                    {chosen && (
                      <TextField
                        label={`Membership in ${g.name} ends`}
                        type="date"
                        help="Optional."
                        value={chosen.expires_at?.slice(0, 10) ?? ''}
                        onChange={(e) =>
                          edit({ groups: draft.groups.map((m) => (m.group_id === g.id ? { group_id: g.id, expires_at: e.target.value ? `${e.target.value}T23:59:59Z` : undefined } : m)) })
                        }
                      />
                    )}
                  </Fragment>
                )
              })
            )}
            {fieldError('groups') && <p className="field__error">{fieldError('groups')}</p>}
          </fieldset>
          {choices.roles.length > 0 && (
            <fieldset className="checks">
              <legend>Roles</legend>
              <p className="field__help">An invitation that gives roles is sent for approval.</p>
              {choices.roles.map((r) => {
                const chosen = draft.roles.find((x) => x.role_id === r.id)
                const set = (change: Partial<NonNullable<typeof chosen>>) => edit({ roles: draft.roles.map((x) => (x.role_id === r.id ? { ...x, ...change } : x)) })
                return (
                  <Fragment key={r.id}>
                    <Checkbox
                      label={r.name}
                      checked={!!chosen}
                      onChange={(e) => edit({ roles: e.target.checked ? [...draft.roles, { role_id: r.id, scope: { type: 'global' } }] : draft.roles.filter((x) => x.role_id !== r.id) })}
                    />
                    {chosen && (
                      <>
                        <Select
                          label={`Where ${r.name} counts`}
                          value={chosen.scope.type}
                          onChange={(e) => set({ scope: { type: e.target.value as typeof chosen.scope.type }, centres: undefined })}
                        >
                          <option value="global">The whole organisation</option>
                          <option value="groups">Some groups</option>
                          <option value="cost_centres">Some cost centres</option>
                        </Select>
                        {chosen.scope.type === 'groups' && (
                          <>
                            <ScopeGroups legend={`Groups ${r.name} counts for`} groups={choices.groups} chosen={chosen.scope.group_ids ?? []} onChange={(group_ids) => set({ scope: { ...chosen.scope, group_ids } })} />
                            <Checkbox label="Include the groups below" checked={chosen.scope.include_descendants ?? false} onChange={(e) => set({ scope: { ...chosen.scope, include_descendants: e.target.checked } })} />
                          </>
                        )}
                        {chosen.scope.type === 'cost_centres' && (
                          <TextField
                            label={`Cost centres ${r.name} counts for`}
                            help="Separate them with commas. For example CC-100, CC-200."
                            value={chosen.centres ?? chosen.scope.values?.join(', ') ?? ''}
                            autoComplete="off"
                            spellCheck={false}
                            onChange={(e) => set({ centres: e.target.value })}
                          />
                        )}
                      </>
                    )}
                  </Fragment>
                )
              })}
              {fieldError('roles') && <p className="field__error">{fieldError('roles')}</p>}
            </fieldset>
          )}
          <TextField label="Access starts on" type="date" value={draft.activeFrom} help="Optional. Before then they see the date and their welcome note." onChange={(e) => edit({ activeFrom: e.target.value })} error={fieldError('active_from')} />
          <TextField label="Access ends on" type="date" value={draft.expiresOn} help="Optional, for contractors and temporary staff." onChange={(e) => edit({ expiresOn: e.target.value })} error={fieldError('expires_at')} />
          <TextField label="Welcome note" value={draft.welcomeNote} maxLength={1000} help="Shown to them on their first day." onChange={(e) => edit({ welcomeNote: e.target.value })} error={fieldError('welcome_note')} />
          <TextField label="Note for admins" value={draft.note} maxLength={500} help="Only admins see it." onChange={(e) => edit({ note: e.target.value })} error={fieldError('note')} />
        </div>
      ) : (
        invite &&
        badge && (
          <>
            <p className="rows__meta">
              <StatusBadge tone={open ? 'running' : 'neutral'}>{statusText[invite.status]}</StatusBadge>
              {open && <StatusBadge tone={badge.tone}>{badge.text}</StatusBadge>}
              {invite.flagged && <StatusBadge tone="danger">{flaggedText}</StatusBadge>}
            </p>
            <dl className="facts" data-tour="pending-facts">
              <dt>Groups</dt>
              <dd>{invite.groups.length === 0 ? 'None' : invite.groups.map((g) => g.group_name + (g.expires_at ? ` (until ${when(g.expires_at)})` : '')).join(', ')}</dd>
              <dt>Roles</dt>
              <dd>{invite.roles.length === 0 ? 'None' : invite.roles.map((r) => `${r.role_name} (${scopeText(r.scope, names)})`).join('; ')}</dd>
              <dt>Sign-in</dt>
              <dd>{invite.github_login ? `GitHub as ${invite.github_login}` : 'Their firm account'}</dd>
              <dt>Starts</dt>
              <dd>{invite.active_from ? dayText(invite.active_from) : 'At their first sign-in'}</dd>
              <dt>Ends</dt>
              <dd>{invite.expires_at ? when(invite.expires_at) : 'Does not end'}</dd>
              <dt>Invited by</dt>
              <dd>
                {invite.invited_by_name || 'Someone who has left'} on {when(invite.created_at)}
              </dd>
              {invite.claimed_at && (
                <>
                  <dt>Claimed</dt>
                  <dd>
                    {when(invite.claimed_at)}, matched by {invite.match_method.replace('_', ' ')}
                  </dd>
                </>
              )}
              {invite.note && (
                <>
                  <dt>Note</dt>
                  <dd>{invite.note}</dd>
                </>
              )}
            </dl>
            <section aria-labelledby="first-day-heading" data-tour="pending-first-day">
              <div className="page__section-header">
                <h2 id="first-day-heading">First day</h2>
                {!previewing && (
                  <Button onClick={() => setPreviewing(true)} data-tour="pending-preview">
                    Preview first day
                  </Button>
                )}
              </div>
              {previewing ? <FirstDayPreview path={`/api/admin/pending-users/${invite.id}/first-day`} /> : <p className="page__hint">See exactly what they will see: welcome, tutorial path and what they may use.</p>}
            </section>
            {open && (
              <>
                <section aria-labelledby="message-heading">
                  <h2 id="message-heading">Invite message</h2>
                  <p className="page__hint">Iglu sends no email. {invite.takes_ticket && invite.can_change ? 'Paste this into your own message, or add it to the onboarding ticket below.' : 'Paste this into your own message or the onboarding ticket.'}</p>
                  <textarea className="field__input field__input--area" readOnly rows={7} value={message} aria-labelledby="message-heading" />
                  {invite.takes_ticket && invite.can_change && <AddToTicket invite={invite.id} />}
                </section>
                <div className="page__actions">
                  <Button loading={busy} onClick={() => act('lookup')} data-tour="pending-lookup">
                    Look up again
                  </Button>
                  {invite?.can_change && (
                    <Button variant="danger" loading={busy} onClick={() => act('revoke')} data-tour="pending-revoke">
                      Revoke
                    </Button>
                  )}
                </div>
                {!invite?.can_change && <p className="page__hint">This invitation also gives a role or a group outside yours, so only an admin for the whole organisation can edit or revoke it.</p>}
              </>
            )}
          </>
        )
      )}
      {error && !field && (
        <p className="notice notice--error" role="alert">
          {error.detail || 'Unable to save. Check your connection and try again.'}
        </p>
      )}
      {draft && (
        <div className="savebar" role="region" aria-label="Unsaved invitation">
          <span>{invite ? 'Unsaved changes' : 'New invitation, not saved'}</span>
          <Button onClick={() => (invite ? (setDraft(undefined), setError(undefined)) : navigate('/admin/users/pending'))}>{invite ? 'Discard' : 'Cancel'}</Button>
          <Button variant="primary" loading={busy} onClick={save} data-tour="pending-save">
            {invite ? 'Save invitation' : 'Invite'}
          </Button>
        </div>
      )}
      <StepUp open={askSignIn} onClose={() => setAskSignIn(false)} draft={draft} />
    </main>
  )
}

/** Adds the invite message to a ticket the onboarding already has (spec §4.2, §13.5). */
function AddToTicket({ invite }: { invite: string }) {
  const [number, setNumber] = useState('')
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState('')
  const [added, setAdded] = useState<{ number: string; url: string; connection_name: string }>()
  const add = (e: FormEvent) => {
    e.preventDefault()
    setAdded(undefined)
    if (!number.trim()) return setProblem('Enter the ticket’s number.')
    setBusy(true)
    setProblem('')
    sendJSON<{ number: string; url: string; connection_name: string }>('POST', `${path}/${invite}/ticket`, { number: number.trim() })
      .then(
        (to) => {
          setAdded(to)
          setNumber('')
        },
        (err: unknown) => setProblem((err instanceof ApiError && err.detail) || 'Unable to add the message. Check your connection and try again.'),
      )
      .finally(() => setBusy(false))
  }
  return (
    <form className="page__form" onSubmit={add} noValidate data-tour="pending-ticket">
      <TextField label="Onboarding ticket" help="The number of a ticket you already have, such as RITM0010009 or HR-12. The message becomes a comment on it." value={number} error={problem || undefined} maxLength={120} autoComplete="off" onChange={(e) => setNumber(e.target.value)} />
      <div>
        <Button type="submit" loading={busy}>
          Add to ticket
        </Button>
      </div>
      {added && (
        <p className="notice" role="status">
          Added to{' '}
          <a href={added.url} target="_blank" rel="noreferrer">
            {added.number}
          </a>{' '}
          in {added.connection_name}.
        </p>
      )}
    </form>
  )
}
