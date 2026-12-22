import { useEffect, useState, type FormEvent } from 'react'
import { useOutletContext, useSearchParams } from 'react-router'
import { ApiError, getJSON, type AuditEvent, type Me } from '../api/client'
import { Button, ButtonLink, EmptyState, ErrorState, Select, Skeleton, StatusBadge, TextField, Time } from '../components'
import { auditPath, detailLines, filterFrom, filterNames, outcomeTone } from './auditView'
import { providerName } from './profileCopy'
import './shell.css'
import { dateFormat } from '../time'

// Intl's format getter is bound, so it can be held on its own.
const fmt = dateFormat({ dateStyle: 'medium', timeStyle: 'medium' }).format
const when = (iso: string) => fmt(new Date(iso))
const plural = new Intl.PluralRules('en')
const count = (n: number) => `${n.toLocaleString()} ${plural.select(n) === 'one' ? 'event' : 'events'}`
const outcomeWord = { success: 'Succeeded', failure: 'Failed', denied: 'Refused' } as const

type Page = { events: AuditEvent[]; next_before?: number }
type Verified = { ok: boolean; checked: number; broken_at?: number }

/** Admin → Audit log: search what happened, export it and check nobody changed it (spec §21). */
export function Audit() {
  const me = useOutletContext<Me>()
  const [params, setParams] = useSearchParams()
  const filter = filterFrom(params)
  const path = auditPath('/api/admin/audit', filter)
  const [page, setPage] = useState<Page>()
  const [error, setError] = useState<ApiError>()
  const [attempt, setAttempt] = useState(0)
  const [older, setOlder] = useState<'idle' | 'busy' | 'failed'>('idle')

  useEffect(() => {
    let current = true
    setPage(undefined)
    setError(undefined)
    getJSON<Page>(path).then(
      (data) => current && setPage(data),
      (e: unknown) => current && setError(e instanceof ApiError ? e : new ApiError(0)),
    )
    return () => {
      current = false
    }
  }, [path, attempt])

  const search = (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault()
    const form = new FormData(e.currentTarget)
    const next = new URLSearchParams()
    for (const name of filterNames) {
      const value = String(form.get(name) ?? '').trim()
      if (value) next.set(name, value)
    }
    setParams(next)
  }
  const clear = () => setParams(new URLSearchParams())

  const showOlder = () => {
    if (!page?.next_before) return
    setOlder('busy')
    getJSON<Page>(auditPath('/api/admin/audit', filter, { before: page.next_before })).then(
      (more) => {
        setPage({ events: [...page.events, ...more.events], next_before: more.next_before })
        setOlder('idle')
      },
      () => setOlder('failed'),
    )
  }

  const filtered = filterNames.some((name) => filter[name])
  return (
    <main className="page">
      <div className="page__section-header">
        <h1>Audit log</h1>
      </div>
      <p className="page__hint">Every sign-in, change and refusal Iglu has recorded, newest first. Nobody can change or delete an entry.</p>
      <form className="audit__filters" role="search" aria-label="Filter the audit log" onSubmit={search} key={params.toString()} data-tour="audit-filters">
        <TextField label="Action" name="action" defaultValue={filter.action} placeholder="role." help="The start of an action, such as role. or auth.login" autoComplete="off" spellCheck={false} maxLength={100} />
        <Select label="Outcome" name="outcome" defaultValue={filter.outcome ?? ''}>
          <option value="">Any</option>
          <option value="success">Succeeded</option>
          <option value="failure">Failed</option>
          <option value="denied">Refused</option>
        </Select>
        <TextField label="From" name="from" type="date" defaultValue={filter.from} />
        <TextField label="To" name="to" type="date" defaultValue={filter.to} />
        <TextField label="Person’s sign-in name" name="actor_upn" defaultValue={filter.actor_upn} placeholder="name@firm.example" autoComplete="off" spellCheck={false} maxLength={320} />
        <TextField label="Target type" name="target_type" defaultValue={filter.target_type} placeholder="group" autoComplete="off" spellCheck={false} maxLength={100} />
        <TextField label="Target ID" name="target_id" defaultValue={filter.target_id} autoComplete="off" spellCheck={false} maxLength={200} />
        <TextField label="Text in details" name="q" type="search" defaultValue={filter.q} autoComplete="off" maxLength={200} />
        <div className="page__actions">
          <Button variant="primary" type="submit">
            Search
          </Button>
          {filtered && (
            <Button type="button" onClick={clear}>
              Clear filters
            </Button>
          )}
        </div>
      </form>
      <div className="audit__tools">
        {me.permissions.includes('audit.export') && (
          <>
            <ButtonLink href={auditPath('/api/admin/audit/export', filter, { format: 'csv' })} download data-tour="audit-export">
              Export CSV
            </ButtonLink>
            <ButtonLink href={auditPath('/api/admin/audit/export', filter, { format: 'json' })} download>
              Export JSON
            </ButtonLink>
          </>
        )}
        <Verify />
      </div>
      {error ? (
        error.status === 403 ? (
          <ErrorState title="You don’t have access to the audit log">{error.detail || 'Reading it needs the audit.read permission.'}</ErrorState>
        ) : error.status === 422 ? (
          <ErrorState title="Check the filters">{error.detail || 'One of the filters is not valid.'}</ErrorState>
        ) : (
          <ErrorState title="Unable to load the audit log" onRetry={() => setAttempt((n) => n + 1)}>
            Check your connection and try again.
          </ErrorState>
        )
      ) : !page ? (
        <Skeleton label="Loading the audit log" lines={8} />
      ) : page.events.length === 0 ? (
        filtered ? (
          <EmptyState title="No events match these filters" action={<Button onClick={clear}>Clear filters</Button>}>
            Try a shorter action, a wider date range or fewer filters.
          </EmptyState>
        ) : (
          <EmptyState title="Nothing recorded yet">Sign-ins and changes appear here as they happen.</EmptyState>
        )
      ) : (
        <>
          <ul className="rows" aria-label="Audit events" data-tour="audit-list">
            {page.events.map((e) => (
              <AuditRow key={e.id} event={e} />
            ))}
          </ul>
          {page.next_before && (
            <div className="audit__more">
              <Button onClick={showOlder} loading={older === 'busy'}>
                Show older events
              </Button>
              {older === 'failed' && (
                <p className="notice notice--error" role="alert">
                  Unable to load older events. Check your connection and try again.
                </p>
              )}
            </div>
          )}
        </>
      )}
    </main>
  )
}

/** One event: what, who, on what and when, with everything else folded away. */
function AuditRow({ event: e }: { event: AuditEvent }) {
  const details = detailLines(e.details)
  return (
    <li>
      <div className="rows__title">
        <code className="audit__action">{e.action}</code>
        <StatusBadge tone={outcomeTone(e.outcome)}>{outcomeWord[e.outcome]}</StatusBadge>
      </div>
      <div className="rows__meta">
        <Time at={e.ts} exact>{when(e.ts)}</Time>
        <span>{e.actor.name}</span>
        {e.target_type && (
          <span>
            {e.target_type} {e.target_id}
          </span>
        )}
      </div>
      <details className="audit__details">
        <summary>More about event {e.id}</summary>
        <dl>
          {e.actor.roles.length > 0 && <Item name="Roles" value={e.actor.roles.join(', ')} />}
          {e.actor.provider && <Item name="Signed in with" value={providerName[e.actor.provider as keyof typeof providerName] ?? e.actor.provider} />}
          {e.actor.session_id && <Item name="Session" value={e.actor.session_id} />}
          {e.actor.ip && <Item name="IP address" value={e.actor.ip} />}
          {e.actor.user_agent && <Item name="Browser" value={e.actor.user_agent} />}
          {e.request_id && <Item name="Request" value={e.request_id} />}
          {details.map(([name, value]) => (
            <Item key={name} name={name} value={value} />
          ))}
        </dl>
      </details>
    </li>
  )
}

const Item = ({ name, value }: { name: string; value: string }) => (
  <div>
    <dt>{name}</dt>
    <dd>{value}</dd>
  </div>
)

/** Walks the whole chain on the server and says whether every entry still matches its hash. */
function Verify() {
  const [state, setState] = useState<{ status: 'idle' | 'busy' | 'failed' } | { status: 'done'; result: Verified }>({ status: 'idle' })
  const verify = () => {
    setState({ status: 'busy' })
    getJSON<Verified>('/api/admin/audit/verify').then(
      (result) => setState({ status: 'done', result }),
      () => setState({ status: 'failed' }),
    )
  }
  return (
    <>
      <Button onClick={verify} loading={state.status === 'busy'} data-tour="audit-verify">
        Check the chain
      </Button>
      {state.status === 'done' &&
        (state.result.ok ? (
          <p className="notice" role="status">
            The chain is intact. {count(state.result.checked)} checked.
          </p>
        ) : (
          <p className="notice notice--error" role="alert">
            The chain is broken at event {state.result.broken_at}. Entries from there on may have been changed. Tell your security team.
          </p>
        ))}
      {state.status === 'failed' && (
        <p className="notice notice--error" role="alert">
          Unable to check the chain. Check your connection and try again.
        </p>
      )}
    </>
  )
}
