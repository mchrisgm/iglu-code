import { useState } from 'react'
import { Link, useSearchParams } from 'react-router'
import { ApiError, getJSON, sendJSON, type MockPerson } from '../api/client'
import type { components } from '../api/schema'
import { Button, EmptyState, ErrorState, Select, Skeleton, StatusBadge } from '../components'
import { NotFound } from './NotFound'
import './shell.css'
import { providerName } from './ticketView'
import { useLoad } from './useLoad'

type MockTicket = components['schemas']['MockTicket']
type Do = 'approve' | 'reject' | 'close'

const done: Record<Do, string> = { approve: 'Approved', reject: 'Rejected', close: 'Closed' }

/**
 * The stand-in for the pages of ServiceNow and Jira in mock mode (spec §30),
 * where the links of tickets lead. Outside mock mode the list answers 404 and
 * so does this page.
 */
export function MockTickets() {
  const [params] = useSearchParams()
  const number = params.get('number')
  const loaded = useLoad(() => Promise.all([getJSON<{ tickets: MockTicket[] }>('/api/mock/tickets'), getJSON<{ people: MockPerson[] }>('/api/mock/people?provider=microsoft')]))
  const [by, setBy] = useState('')
  const [notice, setNotice] = useState<{ text: string; error?: boolean }>()
  if (loaded.status === 'error' && loaded.error.status === 404) return <NotFound />
  const act = (t: MockTicket, what: Do) =>
    sendJSON('POST', `/api/mock/tickets/${encodeURIComponent(t.number)}`, { do: what, ...(by && { by }) }).then(
      () => {
        setNotice({ text: `${done[what]} ${t.number}. Iglu hears of it within seconds.` })
        loaded.refresh()
      },
      (e: unknown) => setNotice({ error: true, text: (e instanceof ApiError && e.detail) || `Unable to change ${t.number}. Check your connection and try again.` }),
    )
  const shown = loaded.status === 'ready' ? loaded.data[0].tickets.filter((t) => !number || t.number === number) : []
  return (
    <main className="page">
      <h1>Simulated ServiceNow and Jira</h1>
      <p className="page__hint">
        In demo mode tickets go here instead of a real tool. They last until the server restarts.
        {number && (
          <>
            {' '}
            <Link to="/mock/tickets">Show all tickets</Link>
          </>
        )}
      </p>
      {notice && (
        <p className={`notice${notice.error ? ' notice--error' : ''}`} role={notice.error ? 'alert' : 'status'}>
          {notice.text}
        </p>
      )}
      {loaded.status === 'loading' && <Skeleton label="Loading the tickets" lines={6} />}
      {loaded.status === 'error' && (
        <ErrorState title="Unable to load the tickets" onRetry={loaded.retry}>
          Check your connection and try again.
        </ErrorState>
      )}
      {loaded.status === 'ready' && (
        <>
          <Select label="Act as" help="Who approves, rejects or closes. Iglu refuses a decision by the person who asked." value={by} onChange={(e) => setBy(e.target.value)}>
            <option value="">Someone Iglu does not know</option>
            {loaded.data[1].people.map((p) => (
              <option key={p.code} value={p.code}>
                {p.name}
              </option>
            ))}
          </Select>
          {shown.length === 0 ? (
            <EmptyState title={number ? `There is no ticket ${number}` : 'No tickets yet'}>Report a problem or ask for data, and its ticket appears here within seconds.</EmptyState>
          ) : (
            <ul className="rows" aria-label="Tickets">
              {shown.map((t) => (
                <Row key={t.number} ticket={t} act={(what) => act(t, what)} />
              ))}
            </ul>
          )}
        </>
      )}
    </main>
  )
}

function Row({ ticket: t, act }: { ticket: MockTicket; act: (what: Do) => void }) {
  const { short_description, summary, description } = t.fields
  return (
    <li data-tour="mock-ticket">
      <div className="rows__title">
        <span className="rows__wrap">
          {t.number} {short_description ?? summary}
        </span>
        <StatusBadge tone="neutral">{t.state}</StatusBadge>
      </div>
      <div className="rows__meta">
        <span>
          {providerName[t.provider]}, {t.target}
        </span>
        {t.files.map((f) => (
          <span key={f}>Attached: {f}</span>
        ))}
      </div>
      {description && <p className="problem__text">{description}</p>}
      {t.comments.map((c, i) => (
        <p key={i} className="settings__help problem__text">
          Comment: {c}
        </p>
      ))}
      <div className="settings__actions">
        <Button onClick={() => act('approve')} aria-label={`Approve ${t.number}`}>
          Approve
        </Button>
        <Button onClick={() => act('reject')} aria-label={`Reject ${t.number}`}>
          Reject
        </Button>
        <Button onClick={() => act('close')} aria-label={`Close ${t.number}`}>
          Close
        </Button>
      </div>
    </li>
  )
}
