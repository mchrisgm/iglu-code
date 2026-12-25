import { useEffect, useId, useRef, useState, type FormEvent } from 'react'
import { ApiError, getJSON, sendJSON, type AssistantRight, type CliToken, type McpCall, type McpLevel } from '../api/client'
import { Button, Dialog, EmptyState, ErrorState, Icon, Select, Skeleton, StatusBadge, TextField, Time } from '../components'
import { dateFormat } from '../time'
import { AssistantCalls } from './AssistantCalls'
import { AssistantRights, AssistantsOff } from './AssistantRights'
import { useAtHome } from './atHome'
import { assistantName, givenRights, keptWork, keyLifetimes, levelText, newKey, rightsLine, setups, type KeyDraft } from './assistantView'
import { Snippet } from './SshKeys'
import { StepUp } from './StepUp'
import { useLoad } from './useLoad'

const day = dateFormat({ dateStyle: 'medium' })
const dateTime = dateFormat({ dateStyle: 'medium', timeStyle: 'short' })

type Activity = { mcp: McpLevel; address: string; rights: AssistantRight[]; calls: McpCall[] }

/**
 * Profile → AI assistants (extension spec §54): how one connects, which are
 * connected, keys for those that have no sign-in, and what they did.
 * `kept` is what was being done here before the person had to sign in again.
 */
export function Assistants({ kept }: { kept: unknown }) {
  const activity = useLoad(() => getJSON<Activity>('/api/me/mcp-calls'))
  const tokens = useLoad(() => getJSON<{ tokens: CliToken[] }>('/api/me/cli-tokens'))
  const [work] = useState(() => keptWork(kept))
  const [making, setMaking] = useState(!!work.key)
  const { refresh } = tokens
  // The Shell sends a signed-out person to sign in.
  if (activity.status === 'error' && activity.error.status === 401) return null
  const data = activity.status === 'ready' ? activity.data : undefined
  const allowed = !!data && data.mcp !== 'off'
  return (
    <section id="assistants" aria-labelledby="assistants-heading" data-tour="profile-assistants">
      <div className="page__section-header">
        <h2 id="assistants-heading">AI assistants</h2>
        {allowed && (
          <Button icon="plus" onClick={() => setMaking(true)} data-tour="assistant-key-new">
            Make a key
          </Button>
        )}
      </div>
      {activity.status === 'loading' && <Skeleton label="Loading your AI assistants" />}
      {activity.status === 'error' && (
        <ErrorState title="Can’t load your AI assistants" onRetry={activity.retry}>
          Check your connection and try again.
        </ErrorState>
      )}
      {data && !allowed && (
        <p className="notice" data-tour="assistants-off">
          <Icon name="lock" /> <AssistantsOff />
        </p>
      )}
      {allowed && (
        <>
          <p className="page__hint">{levelText[data.mcp]} What it reads goes to the AI service it uses.</p>
          <Setup address={data.address} />
        </>
      )}
      <Connections list={tokens} allowed={allowed} confirm={work.confirm} />
      {data && (allowed || data.calls.length > 0) && <AssistantCalls calls={data.calls} />}
      {making && allowed && <KeyDialog kept={work.key} level={data.mcp} offered={data.rights} address={data.address} onMade={refresh} onClose={() => setMaking(false)} />}
    </section>
  )
}

function Setup({ address }: { address: string }) {
  const [chosen, setChosen] = useState(setups[0].id)
  const setup = setups.find((s) => s.id === chosen) ?? setups[0]
  return (
    <div className="page__form" data-tour="assistant-setup">
      <h3>Connect an assistant</h3>
      <Select label="Assistant" value={chosen} onChange={(e) => setChosen(e.target.value)} data-tour="assistant-setup-which">
        {setups.map((s) => (
          <option key={s.id} value={s.id}>
            {s.name}
          </option>
        ))}
      </Select>
      <p>{setup.before}</p>
      <Snippet name={setup.what} text={setup.text(address)} />
      <p>{setup.after}</p>
    </div>
  )
}

type Tokens = ReturnType<typeof useLoad<{ tokens: CliToken[] }>>

function Connections({ list, allowed, confirm }: { list: Tokens; allowed: boolean; confirm?: string }) {
  const atHome = useAtHome()
  // A device at home was asked for the passcode once, so its rights never rest.
  const asksAgain = (t: CliToken) => !atHome && t.scopes.includes('mcp:admin')
  const [working, setWorking] = useState('')
  const [outcome, setOutcome] = useState<{ tone: 'ok' | 'error'; text: string }>()
  const [askSignIn, setAskSignIn] = useState<string>()
  const result = useRef<HTMLParagraphElement>(null)
  // A row can go with its button, so focus moves to what happened.
  useEffect(() => {
    if (outcome?.tone === 'ok') result.current?.focus()
  }, [outcome])
  const { refresh } = list

  const change = (id: string, call: Promise<unknown>, done: string, what: string) => {
    setWorking(id)
    setOutcome(undefined)
    call
      .then(
        () => {
          setOutcome({ tone: 'ok', text: done })
          refresh()
        },
        (e: unknown) => {
          if (e instanceof ApiError && e.code === 'step_up_required') setAskSignIn(id)
          else setOutcome({ tone: 'error', text: (e instanceof ApiError && e.detail) || `Unable to ${what}. Check your connection and try again.` })
        },
      )
      .finally(() => setWorking(''))
  }
  const confirmAdmin = (id: string) =>
    change(id, sendJSON('POST', `/api/me/cli-tokens/${id}/confirm`), 'Admin access confirmed. Go back to the assistant and let it try again.', 'confirm the admin access')
  // The person pressed the button, was sent to sign in again, and is back.
  const once = useRef(false)
  useEffect(() => {
    if (confirm && !once.current) confirmAdmin(confirm)
    once.current = true
  })

  const assistants = list.status === 'ready' ? list.data.tokens.filter((t) => t.kind !== 'command') : []
  if (list.status === 'error' && list.error.status === 401) return null
  if (list.status === 'ready' && !allowed && !outcome && assistants.length === 0) return null
  return (
    <>
      <h3 id="assistants-connected">Connected</h3>
      {outcome && (
        <p className={outcome.tone === 'ok' ? 'notice' : 'notice notice--error'} role={outcome.tone === 'ok' ? 'status' : 'alert'} tabIndex={-1} ref={result}>
          {outcome.text}
        </p>
      )}
      {list.status === 'loading' && <Skeleton label="Loading your connected assistants" />}
      {list.status === 'error' && (
        <ErrorState title="Can’t load your connected assistants" onRetry={list.retry}>
          Check your connection and try again.
        </ErrorState>
      )}
      {list.status === 'ready' && assistants.length === 0 && (
        <EmptyState title="No assistant is connected">
          One that you connect with the steps above shows here, and you can disconnect it at any time.
        </EmptyState>
      )}
      {assistants.length > 0 && (
        <ul className="rows" aria-labelledby="assistants-connected">
          {assistants.map((t) => (
            <li key={t.id} className="rows__split">
              <div>
                <div className="rows__title rows__long">
                  {assistantName(t)} {t.kind === 'key' && <StatusBadge tone="neutral">Key</StatusBadge>}
                </div>
                <div className="rows__meta">
                  <span>{rightsLine(t.scopes, atHome)}</span>
                  {asksAgain(t) &&
                    (t.admin_until ? (
                      <span>
                        Admin access until <Time at={t.admin_until}>{dateTime.format(new Date(t.admin_until))}</Time>
                      </span>
                    ) : (
                      <span>Admin access rests until you confirm it</span>
                    ))}
                  {t.ip && <span>{t.ip}</span>}
                  <span>
                    Last used <Time at={t.last_used_at}>{dateTime.format(new Date(t.last_used_at))}</Time>
                  </span>
                  <span>
                    Ends <Time at={t.expires_at}>{day.format(new Date(t.expires_at))}</Time>
                  </span>
                </div>
              </div>
              <div className="page__actions">
                {asksAgain(t) && (
                  <Button onClick={() => confirmAdmin(t.id)} disabled={!!working} aria-label={`Confirm admin access for ${assistantName(t)}`} data-tour="assistant-confirm">
                    Confirm admin access
                  </Button>
                )}
                <Button
                  onClick={() => change(t.id, sendJSON('DELETE', `/api/me/cli-tokens/${t.id}`), `${assistantName(t)} is disconnected. It can’t use Iglu any more.`, `disconnect ${assistantName(t)}`)}
                  loading={working === t.id}
                  aria-label={`Disconnect ${assistantName(t)}`}
                  data-tour="assistant-disconnect"
                >
                  Disconnect
                </Button>
              </div>
            </li>
          ))}
        </ul>
      )}
      <StepUp open={!!askSignIn} onClose={() => setAskSignIn(undefined)} draft={{ confirmAssistant: askSignIn }} />
    </>
  )
}

type KeyProps = { kept?: KeyDraft; level: McpLevel; offered: AssistantRight[]; address: string; onMade: () => void; onClose: () => void }

/** A key for an assistant that has no sign-in in the browser (extension spec §51.2). It is shown this once. */
function KeyDialog({ kept, level, offered, address, onMade, onClose }: KeyProps) {
  const formId = useId()
  const [draft, setDraft] = useState(kept ?? newKey)
  const [checked, setChecked] = useState(false)
  const [saving, setSaving] = useState(false)
  const [failed, setFailed] = useState('')
  const [askSignIn, setAskSignIn] = useState(false)
  const [made, setMade] = useState<{ key: string; expires_at: string }>()
  const edit = (patch: Partial<KeyDraft>) => {
    setDraft({ ...draft, ...patch })
    setFailed('')
  }
  const submit = (e: FormEvent) => {
    e.preventDefault()
    setChecked(true)
    if (!draft.name.trim()) return
    setSaving(true)
    setFailed('')
    sendJSON<{ key: string; expires_at: string }>('POST', '/api/me/assistant-keys', { name: draft.name.trim(), days: Number(draft.days), rights: givenRights(offered, draft.unticked) })
      .then(
        (key) => {
          setMade(key)
          onMade()
        },
        (err: unknown) => {
          if (err instanceof ApiError && err.code === 'step_up_required') setAskSignIn(true)
          else setFailed((err instanceof ApiError && err.detail) || 'Unable to make the key. Check your connection and try again.')
        },
      )
      .finally(() => setSaving(false))
  }
  if (made)
    return (
      <Dialog
        open
        onClose={onClose}
        title="Copy your key now"
        footer={
          <Button variant="primary" onClick={onClose} data-tour="assistant-key-done">
            Done
          </Button>
        }
      >
        <p>
          Iglu shows it this once. Until {day.format(new Date(made.expires_at))}, whoever has it can use Iglu as you, so keep it in the assistant’s settings and nowhere else.
        </p>
        <Snippet name="key" text={made.key} />
        <p>The assistant sends it as a bearer token to {address}, which most call a header:</p>
        <Snippet name="header" text={`Authorization: Bearer ${made.key}`} />
      </Dialog>
    )
  return (
    <>
      <Dialog
        open={!askSignIn}
        onClose={onClose}
        title="Make a key for an assistant"
        footer={
          <>
            <Button onClick={onClose}>Cancel</Button>
            <Button type="submit" form={formId} variant="primary" loading={saving} data-tour="assistant-key-save">
              Make key
            </Button>
          </>
        }
      >
        <form id={formId} className="page__form" onSubmit={submit} noValidate>
          <p>For an assistant that can’t open Iglu in a browser to sign in, such as one on a server.</p>
          {failed && (
            <p className="notice notice--error" role="alert">
              {failed}
            </p>
          )}
          <TextField
            label="Name"
            value={draft.name}
            onChange={(e) => edit({ name: e.target.value })}
            maxLength={100}
            autoComplete="off"
            placeholder="Nightly report agent"
            help="Which assistant has it, so you know what to disconnect later."
            error={checked && !draft.name.trim() ? 'Enter a name for the key.' : undefined}
            data-tour="assistant-key-name"
          />
          <Select label="Ends after" value={draft.days} onChange={(e) => edit({ days: e.target.value })} data-tour="assistant-key-days">
            {keyLifetimes.map((d) => (
              <option key={d} value={d}>
                {d} days
              </option>
            ))}
          </Select>
          <AssistantRights offered={offered} level={level} unticked={draft.unticked} onChange={(unticked) => edit({ unticked })} disabled={saving} />
        </form>
      </Dialog>
      <StepUp open={askSignIn} onClose={() => setAskSignIn(false)} draft={{ assistantKey: draft }} />
    </>
  )
}
