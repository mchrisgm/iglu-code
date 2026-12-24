import { useId, useState, type FormEvent } from 'react'
import { Link } from 'react-router'
import { ApiError, getJSON, sendJSON, type AuthProviders, type ScimDirectory, type ScimToken } from '../api/client'
import { Button, Dialog, ErrorState, Select, Skeleton, StatusBadge, TextArea, TextField, Time } from '../components'
import { dateFormat } from '../time'
import { networks, newScimToken, roomForToken, scimNext, tokenState } from './scimView'
import { counted } from './SettingsEdit'
import { Snippet } from './SshKeys'
import { StepUp } from './StepUp'
import { useLoad } from './useLoad'

const when = dateFormat({ dateStyle: 'medium', timeStyle: 'short' }).format
const at = '/api/admin/scim'

/**
 * Settings → Identity: the directory that the firm's identity provider pushes,
 * how it does, and the tokens that let the provider in (extension spec §36.2,
 * §36.8).
 */
export function ScimDirectoryPanel({ canEdit }: { canEdit: boolean }) {
  const loaded = useLoad(() => Promise.all([getJSON<ScimDirectory>(at), getJSON<AuthProviders>('/auth/providers')]))
  const [adding, setAdding] = useState(false)
  const [revoking, setRevoking] = useState<ScimToken>()
  const [askSignIn, setAskSignIn] = useState(false)
  const [notice, setNotice] = useState('')
  const [now, demo] = loaded.status === 'ready' ? [loaded.data[0], loaded.data[1].mock] : []
  const today = new Date()
  const next = now && scimNext(now, today)

  return (
    <section className="transfer__part" aria-labelledby="scim-title" data-tour="scim-directory">
      <div className="settings__heading">
        <h3 id="scim-title">SCIM directory</h3>
        {now && <StatusBadge tone={now.on ? 'success' : 'neutral'}>{now.on ? 'On' : 'Off'}</StatusBadge>}
      </div>
      {loaded.status === 'loading' && <Skeleton label="Loading the SCIM directory" lines={4} />}
      {loaded.status === 'error' && (
        <ErrorState title="Unable to load the SCIM directory" onRetry={loaded.retry}>
          {loaded.error.detail || 'Check your connection and try again.'}
        </ErrorState>
      )}
      {now && (
        <>
          <p className="settings__help">
            The firm’s identity provider can send Iglu its people and groups as they change. Whoever it says has left is out of Iglu within seconds, and comes back when it has them as active again. Iglu also keeps people’s
            department, title, cost centre and manager up to date, and can take their groups from here.
          </p>
          {next && <p className="notice">{next}</p>}
          {notice && (
            <p className="notice" role="status">
              {notice}
            </p>
          )}
          {now.on && now.silent && (
            <p className="notice notice--error" data-tour="scim-silent">
              Nothing has arrived from the provider {now.last_request_at ? 'for longer than usual' : 'since a token was made'}. Iglu may be missing people who join, leave or change groups. Look at the provisioning log at the
              provider.
            </p>
          )}
          <h4>Address to enter at the provider</h4>
          <Snippet name="SCIM address" text={now.address} />
          {demo && now.on && (
            <p>
              <Link to="/mock/scim">Open the simulated provider</Link>
            </p>
          )}
          <h4>What it sent</h4>
          <dl className="facts" data-tour="scim-health">
            <dt>Last request</dt>
            <dd>{now.last_request_at ? <Time at={now.last_request_at}>{when(new Date(now.last_request_at))}</Time> : 'None yet'}</dd>
            <dt>People</dt>
            <dd>
              {now.people}
              {now.inactive > 0 && `, and ${now.inactive} who may not sign in there`}
            </dd>
            <dt>With an account here</dt>
            <dd>{now.bound}</dd>
            <dt>In Iglu, but not sent</dt>
            <dd>
              {now.without_record}
              {now.without_record > 0 && ', who could not sign in with “Let in only people of the SCIM directory” on'}
            </dd>
            <dt>Groups</dt>
            <dd>{now.groups}</dd>
          </dl>
          {now.errors.length > 0 && (
            <>
              <h4>What was refused lately</h4>
              <ul className="rows" aria-label="What was refused lately" data-tour="scim-errors">
                {now.errors.map((e) => (
                  <li key={e.what}>
                    <div className="rows__title">
                      <span className="rows__wrap">{e.what}</span>
                    </div>
                    <div className="rows__meta">
                      <span>{counted(e.times, 'time', 'times')}</span>
                      <span>
                        Last <Time at={e.last_at}>{when(new Date(e.last_at))}</Time>
                      </span>
                    </div>
                  </li>
                ))}
              </ul>
            </>
          )}
          <h4>Tokens</h4>
          {now.tokens.length === 0 ? (
            <p className="settings__help">There is none, so the provider cannot send anything.</p>
          ) : (
            <ul className="rows" aria-label="Tokens" data-tour="scim-tokens">
              {now.tokens.map((t) => {
                const state = tokenState(t, today)
                return (
                  <li key={t.id}>
                    <div className="rows__title">
                      <span className="rows__wrap">{t.label}</span>
                      <StatusBadge tone={state.tone}>{state.text}</StatusBadge>
                    </div>
                    <div className="rows__meta">
                      <span>
                        Made <Time at={t.created_at}>{when(new Date(t.created_at))}</Time>
                        {t.created_by && ` by ${t.created_by}`}
                      </span>
                      <span>{t.last_used_at ? <>Used <Time at={t.last_used_at}>{when(new Date(t.last_used_at))}</Time></> : 'Never used'}</span>
                      <span>Until {when(new Date(t.expires_at))}</span>
                      <span className="rows__wrap">{t.addresses.length > 0 ? `Only from ${t.addresses.join(', ')}` : 'From any address'}</span>
                    </div>
                    {canEdit && (
                      <div className="settings__actions">
                        <Button onClick={() => setRevoking(t)} aria-label={`Revoke ${t.label}`}>
                          Revoke
                        </Button>
                      </div>
                    )}
                  </li>
                )
              })}
            </ul>
          )}
          {canEdit && (
            <div className="page__actions">
              <Button
                onClick={() => {
                  setNotice('')
                  setAdding(true)
                }}
                disabled={!now.issuer || !roomForToken(now, today)}
                data-tour="scim-token-new"
              >
                Make a token
              </Button>
              {now.issuer && !roomForToken(now, today) && <span className="settings__help">Revoke one first: {now.tokens_max} can be good at the same time, so that a new one can take the place of the old.</span>}
            </div>
          )}
        </>
      )}
      {adding && (
        <NewToken
          onClose={() => {
            setAdding(false)
            loaded.refresh()
          }}
          onSignIn={() => {
            setAdding(false)
            setAskSignIn(true)
          }}
        />
      )}
      {revoking && (
        <RevokeToken
          token={revoking}
          onClose={() => setRevoking(undefined)}
          onRevoked={() => {
            setNotice(`${revoking.label} is revoked.`)
            setRevoking(undefined)
            loaded.refresh()
          }}
          onSignIn={() => {
            setRevoking(undefined)
            setAskSignIn(true)
          }}
        />
      )}
      <StepUp open={askSignIn} onClose={() => setAskSignIn(false)} />
    </section>
  )
}

const lifetimes = [365, 180, 90, 30]

/** Makes a token here and shows it once; Iglu gets only its hash. */
function NewToken({ onClose, onSignIn }: { onClose: () => void; onSignIn: () => void }) {
  const formId = useId()
  const [label, setLabel] = useState('')
  const [days, setDays] = useState(lifetimes[0])
  const [from, setFrom] = useState('')
  const [checked, setChecked] = useState(false)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const [made, setMade] = useState<{ token: string; waits: boolean }>()
  const save = async (e: FormEvent) => {
    e.preventDefault()
    setChecked(true)
    if (!label.trim()) return
    setSaving(true)
    setError('')
    try {
      const { token, sha256 } = await newScimToken()
      const waits = await sendJSON('POST', `${at}/tokens`, { label: label.trim(), sha256, days, addresses: networks(from) }).then(
        () => false,
        (e: unknown) => {
          if (e instanceof ApiError && e.code === 'change_proposed') return true
          throw e
        },
      )
      setMade({ token, waits })
    } catch (e) {
      if (e instanceof ApiError && e.code === 'step_up_required') return onSignIn()
      setError((e instanceof ApiError && e.detail) || 'Unable to make the token. Check your connection and try again.')
    } finally {
      setSaving(false)
    }
  }
  if (made)
    return (
      <Dialog
        open
        onClose={onClose}
        title="Copy the token now"
        footer={
          <Button variant="primary" onClick={onClose} data-tour="scim-token-copied">
            I have copied it
          </Button>
        }
      >
        <p>Enter it at the provider. It is shown only here and only now: Iglu keeps no copy that anyone could read.</p>
        {made.waits && <p className="notice">It works once a second person approves the change.</p>}
        <Snippet name="token" text={made.token} />
      </Dialog>
    )
  return (
    <Dialog
      open
      onClose={onClose}
      title="Make a SCIM token"
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button type="submit" form={formId} variant="primary" loading={saving} data-tour="scim-token-make">
            Make token
          </Button>
        </>
      }
    >
      <form id={formId} className="page__form" onSubmit={(e) => void save(e)} noValidate>
        {error && (
          <p className="notice notice--error" role="alert">
            {error}
          </p>
        )}
        <TextField
          label="Label"
          value={label}
          onChange={(e) => setLabel(e.target.value)}
          maxLength={100}
          required
          autoComplete="off"
          help="Where it is used, such as Okta."
          error={checked && !label.trim() ? 'Say where the token is used.' : undefined}
          data-tour="scim-token-label"
        />
        <Select label="Good for" value={days} onChange={(e) => setDays(Number(e.target.value))} help="Iglu tells the admins 30 days before it ends.">
          {lifetimes.map((d) => (
            <option key={d} value={d}>
              {d} days
            </option>
          ))}
        </Select>
        <TextArea
          label="Only from these addresses"
          value={from}
          onChange={(e) => setFrom(e.target.value)}
          rows={3}
          maxLength={3000}
          autoComplete="off"
          spellCheck={false}
          placeholder="203.0.113.0/24"
          help="Optional. The addresses or networks that the provider sends from, one to a line. Empty takes it from anywhere."
        />
      </form>
    </Dialog>
  )
}

function RevokeToken({ token, onClose, onRevoked, onSignIn }: { token: ScimToken; onClose: () => void; onRevoked: () => void; onSignIn: () => void }) {
  const [working, setWorking] = useState(false)
  const [error, setError] = useState('')
  const revoke = () => {
    setWorking(true)
    setError('')
    sendJSON('DELETE', `${at}/tokens/${token.id}`).then(onRevoked, (e: unknown) => {
      if (e instanceof ApiError && e.code === 'step_up_required') return onSignIn()
      setWorking(false)
      setError((e instanceof ApiError && e.detail) || 'Unable to revoke the token. Check your connection and try again.')
    })
  }
  return (
    <Dialog
      open
      onClose={onClose}
      title={`Revoke ${token.label}?`}
      footer={
        <>
          <Button onClick={onClose}>Keep it</Button>
          <Button variant="danger" onClick={revoke} loading={working} data-tour="scim-token-revoke">
            Revoke token
          </Button>
        </>
      }
    >
      <p>Iglu refuses it at once. A provider that still uses it can send nothing more until it is given another one. What it sent stays.</p>
      {error && (
        <p className="notice notice--error" role="alert">
          {error}
        </p>
      )}
    </Dialog>
  )
}
