import { useState } from 'react'
import { Link, useOutletContext } from 'react-router'
import { ApiError, getJSON, post, type Me } from '../api/client'
import { Button, EmptyState, ErrorState, Skeleton, StatusBadge, Time } from '../components'
import { dateFormat } from '../time'
import { kindName, mappingText, queueNote, ticketing, tools, type Mapping, type TicketConnection, type WaitingTicket } from './integrationsView'
import './shell.css'
import { useLoad } from './useLoad'

const when = dateFormat({ dateStyle: 'medium', timeStyle: 'short' }).format

export const noAccess = <ErrorState title="You don’t have access to integrations">Connecting ticketing tools needs the integrations.manage permission.</ErrorState>

export const back = (
  <Link to="/admin/integrations" className="page__back">
    Integrations
  </Link>
)

/** Admin → Integrations (spec §13.5): the ticketing tools, what each kind of request becomes there, and the tickets still waiting. */
export function Integrations() {
  const me = useOutletContext<Me>()
  if (!me.permissions.includes('integrations.manage')) return <main className="page">{noAccess}</main>
  return (
    <main className="page">
      <h1>Integrations</h1>
      <p className="page__hint">Requests and problem reports can become tickets in ServiceNow or Jira. A request never waits for its ticket: when a tool is down, Iglu goes on trying.</p>
      <Ticketing />
      <Queue />
    </main>
  )
}

function Ticketing() {
  const loaded = useLoad(() => Promise.all([getJSON<{ connections: TicketConnection[] }>(ticketing), getJSON<{ mappings: Mapping[] }>(`${ticketing}/mappings`)]))
  if (loaded.status === 'loading') return <Skeleton label="Loading the ticketing connections" lines={6} />
  if (loaded.status === 'error')
    return (
      <ErrorState title="Unable to load the ticketing connections" onRetry={loaded.retry}>
        Check your connection and try again.
      </ErrorState>
    )
  const [{ connections }, { mappings }] = loaded.data
  return (
    <>
      <section aria-labelledby="connections-heading" data-tour="ticket-connections">
        <div className="page__section-header">
          <h2 id="connections-heading">Ticketing connections</h2>
          <Link to="/admin/integrations/new" className="btn btn--primary" data-tour="ticket-connection-new">
            New connection
          </Link>
        </div>
        {connections.length === 0 ? (
          <EmptyState title="No connections yet">Connect ServiceNow or Jira. Until then every request is decided in Iglu, and helpdesk reads problem reports here.</EmptyState>
        ) : (
          <ul className="rows" aria-label="Ticketing connections">
            {connections.map((c) => (
              <li key={c.id}>
                <div className="rows__title">
                  <Link to={`/admin/integrations/${c.id}`}>{c.name}</Link>
                  {!c.enabled && <StatusBadge tone="neutral">Off</StatusBadge>}
                </div>
                <div className="rows__meta">
                  <span>{tools[c.provider]}</span>
                  <span className="rows__wrap">{c.base_url}</span>
                </div>
              </li>
            ))}
          </ul>
        )}
      </section>
      {connections.length > 0 && (
        <section aria-labelledby="mappings-heading" data-tour="ticket-mappings">
          <h2 id="mappings-heading">Which requests become tickets</h2>
          <ul className="rows" aria-label="Which requests become tickets">
            {mappings.map((m) => (
              <li key={m.kind}>
                <div className="rows__title">
                  <Link to={`/admin/integrations/mappings/${m.kind}`}>{kindName[m.kind]}</Link>
                </div>
                <p className="settings__help rows__wrap">{mappingText(m, connections)}</p>
              </li>
            ))}
          </ul>
        </section>
      )}
    </>
  )
}

/** The tickets that have not reached their tool. They say nothing about the request, which not every admin may read. */
function Queue() {
  const loaded = useLoad(() => getJSON<{ tickets: WaitingTicket[]; total: number }>(`${ticketing}/retry-queue`))
  const [trying, setTrying] = useState('')
  const [notice, setNotice] = useState<{ text: string; error?: boolean }>()
  const retry = (t: WaitingTicket) => {
    setTrying(t.id)
    post(`${ticketing}/retry-queue/${t.id}/retry`)
      .then(
        () => setNotice({ text: 'Iglu tries that ticket again within seconds. Refresh to see how it went.' }),
        (e: unknown) => setNotice({ error: true, text: (e instanceof ApiError && e.detail) || 'Unable to try again. Check your connection.' }),
      )
      .finally(() => {
        setTrying('')
        loaded.refresh()
      })
  }
  return (
    <section aria-labelledby="queue-heading" data-tour="ticket-queue">
      <div className="page__section-header">
        <h2 id="queue-heading">Retry queue</h2>
        {loaded.status === 'ready' && <Button onClick={loaded.refresh}>Refresh</Button>}
      </div>
      {notice && (
        <p className={`notice${notice.error ? ' notice--error' : ''}`} role={notice.error ? 'alert' : 'status'}>
          {notice.text}
        </p>
      )}
      {loaded.status === 'loading' && <Skeleton label="Loading the retry queue" lines={3} />}
      {loaded.status === 'error' && (
        <ErrorState title="Unable to load the retry queue" onRetry={loaded.retry}>
          Check your connection and try again.
        </ErrorState>
      )}
      {loaded.status === 'ready' &&
        (loaded.data.total === 0 ? (
          <EmptyState title="Nothing is waiting">Every ticket has reached its tool. One that does not appears here, and Iglu tries it again at least every 10 minutes.</EmptyState>
        ) : (
          <>
            {loaded.data.total > loaded.data.tickets.length && (
              <p className="page__hint">
                The {loaded.data.tickets.length} oldest of {loaded.data.total} are listed.
              </p>
            )}
            <ul className="rows" aria-label="Waiting tickets">
              {loaded.data.tickets.map((t) => (
                <li key={t.id} className="rows__split">
                  <div>
                    <div className="rows__title">
                      <span className="rows__wrap">{queueNote(t)}</span>
                    </div>
                    {t.error && <p className="settings__help rows__wrap">{t.error}</p>}
                    <div className="rows__meta">
                      <span>
                        Since <Time at={t.created_at}>{when(new Date(t.created_at))}</Time>
                      </span>
                      <span>
                        Next try <Time at={t.next_at}>{when(new Date(t.next_at))}</Time>
                      </span>
                      <span>{t.tries === 1 ? '1 try' : `${t.tries} tries`}</span>
                    </div>
                  </div>
                  <Button loading={trying === t.id} onClick={() => retry(t)} aria-label={`Try again now: ${queueNote(t)}`} data-tour="ticket-retry">
                    Try again now
                  </Button>
                </li>
              ))}
            </ul>
          </>
        ))}
    </section>
  )
}
