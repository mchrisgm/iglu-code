import { useState, type FormEvent } from 'react'
import { useOutletContext } from 'react-router'
import { ApiError, getJSON, sendJSON, type AdminUser, type Me } from '../api/client'
import { Button, Dialog, EmptyState, ErrorState, Skeleton, StatusBadge, TextField, Time } from '../components'
import { dateFormat, wallTime } from '../time'
import { commandErrors, commandPath, reasonHeader, requestState, terminalName, type CommandEvent, type CommandExportRequest, type CommandPage, type CommandQuery } from './commandAuditView'
import { PersonPicker } from './PersonPicker'
import { useLoad } from './useLoad'
import { usersPath } from './userView'

const when = dateFormat({ dateStyle: 'medium', timeStyle: 'medium' })
const needs = 'command_audit.read'
const weekAgo = () => `${wallTime(new Date(Date.now() - 7 * 86_400_000)).slice(0, 10)}T00:00`

// People who left too: a read often follows a departure.
const everyone = (q: string) => getJSON<{ users: AdminUser[] }>(usersPath(q, '')).then(({ users }) => users)

/** Admin → Command audit (spec §12.13): read what was typed in igloos' terminals, and answer privacy officers' requests (§21.1). */
export function CommandAudit() {
  const me = useOutletContext<Me>()
  return (
    <main className="page">
      <h1>Command audit</h1>
      <p className="page__hint">
        What people typed in their igloos’ terminals while command audit was on. A person can start a shell that is not recorded, so a command missing
        here may still have been run.
      </p>
      {me.permissions.includes(needs) ? (
        <>
          <Requests me={me} />
          <Reader />
        </>
      ) : (
        <ErrorState title="You don’t have access to recorded commands">Only command auditors can read them. Administrators cannot, unless someone gives them that role.</ErrorState>
      )}
    </main>
  )
}

type Read = { query: CommandQuery; people: boolean; igloos: boolean } & ({ status: 'loading' } | { status: 'error'; error: ApiError } | { status: 'ready'; page: CommandPage; older: 'idle' | 'busy' | 'failed' })

/** Asks who, where, when and why, then shows a page of commands at a time. Each page is a read, and audited. */
function Reader() {
  const [query, setQuery] = useState<CommandQuery>(() => ({ user: '', igloo: '', from: weekAgo(), to: '', reason: '' }))
  const [checked, setChecked] = useState(false)
  const [read, setRead] = useState<Read>()
  const edit = (change: Partial<CommandQuery>) => setQuery((q) => ({ ...q, ...change }))
  const errors = checked ? commandErrors(query) : {}

  const load = (q: CommandQuery, before?: string) => getJSON<CommandPage>(commandPath(q, before), reasonHeader(q.reason))
  // An answer to an earlier question must not replace a later one's.
  const answer = (asked: Read, then: Read) => setRead((now) => (now === asked ? then : now))
  const start = (q: CommandQuery) => {
    const shown = { query: q, people: !q.user, igloos: !q.igloo }
    const asked: Read = { ...shown, status: 'loading' }
    setRead(asked)
    load(q).then(
      (page) => answer(asked, { ...shown, status: 'ready', page, older: 'idle' }),
      (e: unknown) => answer(asked, { ...shown, status: 'error', error: e instanceof ApiError ? e : new ApiError(0) }),
    )
  }
  const submit = (e: FormEvent) => {
    e.preventDefault()
    setChecked(true)
    if (Object.keys(commandErrors(query)).length === 0) start(query)
  }
  const more = () => {
    if (read?.status !== 'ready' || !read.page.next_before) return
    const asked: Read = { ...read, older: 'busy' }
    setRead(asked)
    load(read.query, read.page.next_before).then(
      (next) => answer(asked, { ...read, page: { events: [...read.page.events, ...next.events], next_before: next.next_before }, older: 'idle' }),
      () => answer(asked, { ...read, older: 'failed' }),
    )
  }
  const igloosOf = (q: string) =>
    getJSON<{ igloos: { id: string; name: string; owner_name: string }[] }>(`/api/admin/command-audit/igloos?${new URLSearchParams({ q, ...(query.user && { user: query.user }) })}`).then(({ igloos }) =>
      igloos.map((i) => ({ id: i.id, name: `${i.name} (${i.owner_name})` })),
    )

  return (
    <section aria-labelledby="read-heading">
      <h2 id="read-heading">Read commands</h2>
      <form className="command-audit__form" noValidate onSubmit={submit} data-tour="command-audit-form">
        <div className="command-audit__pick">
          <PersonPicker none="Anyone" value={query.user} error={errors.user} find={everyone} onChange={(user) => edit({ user, igloo: '' })} />
        </div>
        <div className="command-audit__pick">
          <PersonPicker key={query.user} label="Igloo" search="Find an igloo" placeholder="Part of its name" none={query.user ? 'All of this person’s' : 'Any'} value={query.igloo} find={igloosOf} onChange={(igloo) => edit({ igloo })} />
        </div>
        <div className="command-audit__pick">
          <TextField label="From" type="datetime-local" value={query.from} error={errors.from} onChange={(e) => edit({ from: e.target.value })} />
          <TextField label="To" type="datetime-local" help="Leave empty for now." value={query.to} error={errors.to} onChange={(e) => edit({ to: e.target.value })} />
        </div>
        <div className="command-audit__reason">
          <TextField
            label="Reason"
            help="Recorded in the audit log with your name, once for each page you load. 10 to 500 characters."
            placeholder="Case 42: unusual traffic from this igloo"
            value={query.reason}
            error={errors.reason}
            maxLength={500}
            autoComplete="off"
            onChange={(e) => edit({ reason: e.target.value })}
          />
        </div>
        <div className="page__actions">
          <Button variant="primary" type="submit" loading={read?.status === 'loading'} data-tour="command-audit-read">
            Read commands
          </Button>
        </div>
      </form>
      {read?.status === 'loading' && <Skeleton label="Reading commands" lines={6} />}
      {read?.status === 'error' &&
        (read.error.status === 422 ? (
          <ErrorState title="Check what you asked for">{read.error.detail}</ErrorState>
        ) : (
          <ErrorState title="Unable to read the commands" onRetry={() => start(read.query)}>
            {read.error.status === 403 ? read.error.detail : 'Check your connection and try again.'}
          </ErrorState>
        ))}
      {read?.status === 'ready' && (
        <>
          <p className="command-audit__count" role="status">
            {read.page.events.length === 0
              ? ''
              : `${read.page.events.length.toLocaleString()} ${read.page.events.length === 1 ? 'command' : 'commands'}, newest first${read.page.next_before ? '. There are older ones' : ''}`}
          </p>
          {read.page.events.length === 0 ? (
            <EmptyState title="No commands recorded">
              Nothing was typed in that time, command audit was off, or the commands are older than Iglu keeps them. Try a longer time.
            </EmptyState>
          ) : (
            <ol className="rows" aria-label="Commands" data-tour="command-audit-list">
              {read.page.events.map((e) => (
                <CommandRow key={e.id} event={e} person={read.people} igloo={read.igloos} />
              ))}
            </ol>
          )}
          {read.page.next_before && (
            <div className="audit__more">
              <Button onClick={more} loading={read.older === 'busy'}>
                Show older commands
              </Button>
              {read.older === 'failed' && (
                <p className="notice notice--error" role="alert">
                  Unable to load older commands. Check your connection and try again.
                </p>
              )}
            </div>
          )}
        </>
      )}
    </section>
  )
}

function CommandRow({ event: e, person, igloo }: { event: CommandEvent; person: boolean; igloo: boolean }) {
  return (
    <li>
      <pre className="command-audit__line">{e.command}</pre>
      <div className="rows__meta">
        <Time at={e.at} exact>
          {when(e.at)}
        </Time>
        {person && <span>{e.user_name}</span>}
        {igloo && <span>{e.igloo_name}</span>}
        <span className="rows__wrap">in {e.cwd}</span>
        {e.tty && <span>{terminalName(e.tty)}</span>}
        {e.exit_code !== 0 && <span>exit code {e.exit_code}</span>}
      </div>
    </li>
  )
}

/** Privacy officers' requests to put someone's commands in an export of their data. */
function Requests({ me }: { me: Me }) {
  const loaded = useLoad(() => getJSON<{ requests: CommandExportRequest[] }>('/api/admin/command-audit/requests'))
  const [deciding, setDeciding] = useState<{ request: CommandExportRequest; approve: boolean }>()
  const all = loaded.status === 'ready' ? loaded.data.requests : []
  const waiting = all.filter((r) => r.status === 'waiting')
  const answered = all.filter((r) => r.status !== 'waiting')
  return (
    <section aria-labelledby="requests-heading" data-tour="command-audit-requests">
      <h2 id="requests-heading">Requests for a personal data export</h2>
      {loaded.status === 'loading' && <Skeleton label="Loading requests" lines={2} />}
      {loaded.status === 'error' && (
        <ErrorState title="Unable to load requests" onRetry={loaded.retry}>
          Check your connection and try again.
        </ErrorState>
      )}
      {loaded.status === 'ready' && waiting.length === 0 && <p className="page__hint">No request waits for an answer. When a privacy officer needs someone’s commands for an export of their data, they ask here.</p>}
      {waiting.length > 0 && (
        <ul className="rows" aria-label="Waiting requests">
          {waiting.map((r) => (
            <RequestRow key={r.id} request={r}>
              {r.subject.id === me.id || r.requested_by.id === me.id ? (
                <p className="rows__source">Another command auditor has to answer this one.</p>
              ) : (
                <div className="page__actions">
                  <Button variant="primary" onClick={() => setDeciding({ request: r, approve: true })} data-tour="command-audit-agree">
                    Agree…
                  </Button>
                  <Button onClick={() => setDeciding({ request: r, approve: false })}>Decline…</Button>
                </div>
              )}
            </RequestRow>
          ))}
        </ul>
      )}
      {answered.length > 0 && (
        <details className="audit__details">
          <summary>Answered requests ({answered.length})</summary>
          <ul className="rows" aria-label="Answered requests">
            {answered.map((r) => (
              <RequestRow key={r.id} request={r} />
            ))}
          </ul>
        </details>
      )}
      {deciding && (
        <Decide
          {...deciding}
          onClose={() => setDeciding(undefined)}
          onDone={() => {
            setDeciding(undefined)
            loaded.refresh()
          }}
        />
      )}
    </section>
  )
}

function RequestRow({ request: r, children }: { request: CommandExportRequest; children?: React.ReactNode }) {
  const state = requestState(r)
  return (
    <li>
      <div className="rows__title">
        <span>
          {r.requested_by.name} asks for the commands of {r.subject.name}
        </span>
        <StatusBadge tone={state.tone}>{state.word}</StatusBadge>
      </div>
      <p className="rows__wrap command-audit__why">{r.reason}</p>
      <div className="rows__meta">
        <span>{state.text}</span>
        {r.comment && <span className="rows__wrap">“{r.comment}”</span>}
      </div>
      {children}
    </li>
  )
}

function Decide({ request: r, approve, onClose, onDone }: { request: CommandExportRequest; approve: boolean; onClose: () => void; onDone: () => void }) {
  const [comment, setComment] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string>()
  const send = () => {
    setBusy(true)
    setError(undefined)
    sendJSON('PUT', `/api/admin/command-audit/requests/${r.id}`, { approve, comment: comment.trim() }).then(onDone, (e: unknown) => {
      setBusy(false)
      setError(e instanceof ApiError && e.status === 409 ? 'Someone has answered this request already. Close this and load the page again.' : (e instanceof ApiError && e.detail) || 'Unable to save your answer. Check your connection and try again.')
    })
  }
  return (
    <Dialog
      open
      onClose={onClose}
      title={approve ? `Let ${r.requested_by.name} export the commands of ${r.subject.name}` : `Keep the commands of ${r.subject.name} out of the export`}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant={approve ? 'primary' : 'danger'} loading={busy} onClick={send} data-tour="command-audit-decide">
            {approve ? 'Agree' : 'Decline'}
          </Button>
        </>
      }
    >
      <p>
        {approve
          ? `Their next export of this person’s data holds every command and desktop recording Iglu still keeps, if they make it within 7 days. The export is audited.`
          : `Their export will say that the commands are left out. They can ask again.`}
      </p>
      <TextField label="Comment" value={comment} maxLength={500} help={`Optional. ${r.requested_by.name} sees it.`} onChange={(e) => setComment(e.target.value)} autoComplete="off" />
      {error && (
        <p className="notice notice--error" role="alert">
          {error}
        </p>
      )}
    </Dialog>
  )
}
