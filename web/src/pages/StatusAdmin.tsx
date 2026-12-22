import { useId, useState, type FormEvent } from 'react'
import { Link, useOutletContext } from 'react-router'
import { ApiError, getJSON, sendJSON, type Me } from '../api/client'
import type { components } from '../api/schema'
import { Button, Checkbox, ErrorState, Select, Skeleton, StatusBadge, TextField, Time } from '../components'
import { historyPath } from './historyView'
import { jumpTime } from './liveLogs'
import './shell.css'
import { emptyPost, postRequest, states, type PostDraft, type StatusState } from './statusView'
import { useLoad } from './useLoad'
import { dateFormat } from '../time'

type Page = components['schemas']['StatusPage']
type Incident = components['schemas']['StatusIncident']
type Overrides = {
  overrides: {
    component: string
    state: StatusState
    message: string
    expires_at?: string
  }[]
}

const shortTime = dateFormat({
  dateStyle: 'medium',
  timeStyle: 'short',
}).format
const when = (at: string) => <Time at={at}>{shortTime(new Date(at))}</Time>
const proposed = (e: unknown) => e instanceof ApiError && e.code === 'change_proposed'
const failure = (e: unknown) => (e instanceof ApiError && e.detail) || 'That did not work. Check your connection and try again.'

/** Admin → Status page: set components' states by hand, post incidents and maintenance, update and resolve them (spec §19.6). */
export function StatusAdmin() {
  const loaded = useLoad(() => Promise.all([getJSON<Page>('/status.json'), getJSON<Overrides>('/api/admin/status/overrides'), getJSON<{ incidents: Incident[] }>('/api/admin/status/incidents')]))
  return (
    <main className="page">
      <div className="page__section-header">
        <h1>Status page</h1>
        <a href="/status">Open the status page</a>
      </div>
      <p className="page__hint">Everything here is public on the LAN. Never name a person, an igloo or an address.</p>
      {loaded.status === 'loading' && <Skeleton label="Loading the status page" lines={8} />}
      {loaded.status === 'error' &&
        (loaded.error.status === 403 ? (
          <ErrorState title="You don’t have access to the status page">{loaded.error.detail || 'Managing it needs the status.manage permission.'}</ErrorState>
        ) : (
          <ErrorState title="Unable to load the status page" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        ))}
      {loaded.status === 'ready' && <Loaded page={loaded.data[0]} overrides={loaded.data[1].overrides} incidents={loaded.data[2].incidents} reload={loaded.retry} />}
    </main>
  )
}

function Loaded({ page, overrides, incidents, reload }: { page: Page; overrides: Overrides['overrides']; incidents: Incident[]; reload: () => void }) {
  const canReadHistory = useOutletContext<Me>().permissions.includes('policies.read')
  const names = Object.fromEntries(page.components.map((c) => [c.id, c.name]))
  return (
    <>
      <section aria-labelledby="status-components">
        <h2 id="status-components">Components</h2>
        <ul className="rows" aria-label="Components" data-tour="status-admin-components">
          {page.components.map((c) => {
            const o = overrides.find((o) => o.component === c.id)
            return (
              <li key={c.id} className="rows__split">
                <div className="rows__grow">
                  <div className="rows__title">
                    <span>{c.name}</span>
                  </div>
                  <div className="rows__meta">
                    {o && <span>Set by hand{o.message && `: ${o.message}`}</span>}
                    {o?.expires_at && <span>Until {when(o.expires_at)}</span>}
                    {canReadHistory && (
                      <Link to={historyPath('status_component', c.id)} aria-label={`History of the states set for ${c.name}`}>
                        History
                      </Link>
                    )}
                  </div>
                </div>
                <StatusBadge tone={states[c.state].tone}>{states[c.state].word}</StatusBadge>
                {o && <ClearOverride component={c.id} name={c.name} done={reload} />}
              </li>
            )
          })}
        </ul>
        <SetOverride components={page.components} done={reload} />
      </section>
      <section aria-labelledby="status-post">
        <h2 id="status-post">Post an incident or maintenance</h2>
        <NewPost components={page.components} done={reload} />
      </section>
      <section aria-labelledby="status-posts">
        <h2 id="status-posts">Posts</h2>
        {incidents.length === 0 ? (
          <p className="notice">Nothing posted in the last 90 days.</p>
        ) : (
          <ul className="rows" aria-label="Posts" data-tour="status-admin-posts">
            {incidents.map((i) => (
              <Post key={i.id} incident={i} names={names} done={reload} />
            ))}
          </ul>
        )}
      </section>
    </>
  )
}

function ClearOverride({ component, name, done }: { component: string; name: string; done: () => void }) {
  const [error, setError] = useState('')
  const [waiting, setWaiting] = useState('')
  const clear = () => sendJSON('DELETE', `/api/admin/status/components/${component}/override`).then(done, (e) => (proposed(e) ? setWaiting(failure(e)) : setError(failure(e))))
  return (
    <>
      <Button variant="secondary" onClick={clear} aria-label={`Clear the state set by hand for ${name}`}>
        Clear
      </Button>
      {waiting && (
        <p className="notice" role="status">
          {waiting}
        </p>
      )}
      {error && (
        <p className="notice notice--error" role="alert">
          {error}
        </p>
      )}
    </>
  )
}

function SetOverride({ components, done }: { components: Page['components']; done: () => void }) {
  const [component, setComponent] = useState(components[0]?.id ?? '')
  const [state, setState] = useState<StatusState>('maintenance')
  const [message, setMessage] = useState('')
  const [until, setUntil] = useState('')
  const [error, setError] = useState('')
  const [waiting, setWaiting] = useState('')
  const submit = (e: FormEvent) => {
    e.preventDefault()
    setError('')
    setWaiting('')
    const end = jumpTime(until)
    sendJSON('PUT', `/api/admin/status/components/${component}/override`, {
      state,
      message,
      ...(end ? { expires_at: end } : {}),
    }).then(
      () => {
        setMessage('')
        setUntil('')
        done()
      },
      (e) => (proposed(e) ? setWaiting(failure(e)) : setError(failure(e))),
    )
  }
  return (
    <form className="page__form" onSubmit={submit} aria-label="Set a state by hand" data-tour="status-admin-override">
      <h3>Set a state by hand</h3>
      <Select label="Component" value={component} onChange={(e) => setComponent(e.target.value)}>
        {components.map((c) => (
          <option key={c.id} value={c.id}>
            {c.name}
          </option>
        ))}
      </Select>
      <Select label="State" value={state} onChange={(e) => setState(e.target.value as StatusState)}>
        {(Object.keys(states) as StatusState[]).map((s) => (
          <option key={s} value={s}>
            {states[s].word}
          </option>
        ))}
      </Select>
      <TextField label="Message" help="One line, shown beside the component." maxLength={280} value={message} onChange={(e) => setMessage(e.target.value)} />
      <TextField label="Until" type="datetime-local" help="Leave empty to keep it until you clear it." value={until} onChange={(e) => setUntil(e.target.value)} />
      <p className="page__hint">A state set by hand may need a second person’s approval. To tell people something now, post an incident below.</p>
      {waiting && (
        <p className="notice" role="status">
          {waiting}
        </p>
      )}
      {error && (
        <p className="notice notice--error" role="alert">
          {error}
        </p>
      )}
      <div className="page__actions">
        <Button type="submit" variant="primary">
          Set state
        </Button>
      </div>
    </form>
  )
}

function NewPost({ components, done }: { components: Page['components']; done: () => void }) {
  const [draft, setDraft] = useState<PostDraft>(emptyPost)
  const [error, setError] = useState<{ field?: string; text: string }>()
  const [sending, setSending] = useState(false)
  const bodyId = useId()
  const edit = (change: Partial<PostDraft>) => setDraft((d) => ({ ...d, ...change }))
  const submit = (e: FormEvent) => {
    e.preventDefault()
    setError(undefined)
    setSending(true)
    sendJSON('POST', '/api/admin/status/incidents', postRequest(draft))
      .then(
        () => {
          setDraft(emptyPost)
          done()
        },
        (e) =>
          setError({
            field: e instanceof ApiError ? (e.details.field as string | undefined) : undefined,
            text: failure(e),
          }),
      )
      .finally(() => setSending(false))
  }
  const fieldError = (field: string) => (error?.field === field ? error.text : undefined)
  const maintenance = draft.kind === 'maintenance'
  return (
    <form className="page__form" onSubmit={submit} aria-label="Post an incident or maintenance" data-tour="status-admin-new">
      <Select label="Kind" value={draft.kind} onChange={(e) => edit({ kind: e.target.value as PostDraft['kind'] })}>
        <option value="incident">Incident</option>
        <option value="maintenance">Scheduled maintenance</option>
      </Select>
      <TextField label="Title" maxLength={120} required value={draft.title} error={fieldError('title')} onChange={(e) => edit({ title: e.target.value })} />
      <div className="field">
        <label className="field__label" htmlFor={bodyId}>
          What is happening
        </label>
        <textarea
          id={bodyId}
          className="field__input field__input--area"
          rows={4}
          maxLength={10000}
          value={draft.body}
          aria-describedby={`${bodyId}-note`}
          onChange={(e) => edit({ body: e.target.value })}
        />
        <p id={`${bodyId}-note`} className="field__help">
          Markdown: **bold**, *italic*, lists and links. Images are left out.
        </p>
      </div>
      <fieldset className="checks">
        <legend>Affected components</legend>
        {components.map((c) => (
          <Checkbox
            key={c.id}
            label={c.name}
            checked={draft.components.includes(c.id)}
            onChange={(e) =>
              edit({
                components: e.target.checked ? [...draft.components, c.id] : draft.components.filter((x) => x !== c.id),
              })
            }
          />
        ))}
      </fieldset>
      {!maintenance && (
        <Select label="Impact" value={draft.impact} onChange={(e) => edit({ impact: e.target.value as PostDraft['impact'] })}>
          <option value="degraded">Degraded</option>
          <option value="outage">Down</option>
        </Select>
      )}
      <TextField
        label="Starts"
        type="datetime-local"
        required={maintenance}
        help={maintenance ? undefined : 'Leave empty for now.'}
        error={fieldError('starts_at')}
        value={draft.start}
        onChange={(e) => edit({ start: e.target.value })}
      />
      {maintenance && <TextField label="Ends" type="datetime-local" required error={fieldError('ends_at')} value={draft.end} onChange={(e) => edit({ end: e.target.value })} />}
      {error && !['title', 'starts_at', 'ends_at'].includes(error.field ?? '') && (
        <p className="notice notice--error" role="alert">
          {error.text}
        </p>
      )}
      <div className="page__actions">
        <Button type="submit" variant="primary" loading={sending}>
          Post
        </Button>
      </div>
    </form>
  )
}

function Post({ incident: i, names, done }: { incident: Incident; names: Record<string, string>; done: () => void }) {
  const [note, setNote] = useState('')
  const [resolve, setResolve] = useState(false)
  const [error, setError] = useState('')
  const noteId = useId()
  const open = !i.resolved_at
  const badge = i.resolved_at ? { word: 'Resolved', tone: 'neutral' as const } : states[i.impact]
  const save = (e: FormEvent) => {
    e.preventDefault()
    setError('')
    sendJSON('PATCH', `/api/admin/status/incidents/${i.id}`, {
      version: i.version,
      ...(note.trim() ? { update: note } : {}),
      ...(resolve ? { resolve: true } : {}),
    }).then(
      () => {
        setNote('')
        setResolve(false)
        done()
      },
      (e) => setError(failure(e)),
    )
  }
  return (
    <li className="rows__split">
      <div className="rows__grow">
        <div className="rows__title">
          <span>{i.title}</span>
        </div>
        <div className="rows__meta">
          <span>{i.kind === 'maintenance' ? 'Maintenance' : 'Incident'}</span>
          <span>{i.components.map((c) => names[c] ?? c).join(', ') || 'Iglu'}</span>
          <span>
            From {when(i.starts_at)}
            {i.ends_at && <> to {when(i.ends_at)}</>}
          </span>
          {i.updates.length > 0 && <span>{i.updates.length === 1 ? '1 update' : `${i.updates.length} updates`}</span>}
        </div>
        {open && (
          <form className="page__form" onSubmit={save} aria-label={`Update ${i.title}`}>
            <div className="field">
              <label className="field__label" htmlFor={noteId}>
                Add an update
              </label>
              <textarea id={noteId} className="field__input field__input--area" rows={2} maxLength={10000} value={note} onChange={(e) => setNote(e.target.value)} />
            </div>
            <Checkbox label={i.kind === 'maintenance' ? 'The work is done' : 'Resolved'} checked={resolve} onChange={(e) => setResolve(e.target.checked)} />
            {error && (
              <p className="notice notice--error" role="alert">
                {error}
              </p>
            )}
            <div className="page__actions">
              <Button type="submit" variant="secondary" disabled={!note.trim() && !resolve}>
                Save
              </Button>
            </div>
          </form>
        )}
      </div>
      <StatusBadge tone={badge.tone}>{badge.word}</StatusBadge>
    </li>
  )
}
