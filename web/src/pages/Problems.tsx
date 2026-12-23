import { useId, useState, type FormEvent } from 'react'
import { Link, useParams, useSearchParams } from 'react-router'
import { ApiError, getJSON, sendJSON } from '../api/client'
import { Button, Dialog, EmptyState, ErrorState, Skeleton, StatusBadge, TextArea, Time } from '../components'
import { dateFormat } from '../time'
import { aboutText, closedText, type ProblemReport } from './problemView'
import { Diagnostics } from './ReportProblem'
import { Ticket } from './Ticket'
import { useLoad } from './useLoad'

const when = dateFormat({ dateStyle: 'medium', timeStyle: 'short' }).format
const at = (iso: string) => <Time at={iso}>{when(new Date(iso))}</Time>

const Status = ({ report }: { report: ProblemReport }) => <StatusBadge tone={report.status === 'open' ? 'info' : 'done'}>{report.status === 'open' ? 'Open' : 'Closed'}</StatusBadge>

/** The problems this person reported, on their Requests page (spec §13.5); nothing before the first. */
export function MyProblems() {
  const loaded = useLoad(() => getJSON<{ reports: ProblemReport[] }>('/api/me/problem-reports'))
  if (loaded.status === 'loading' || (loaded.status === 'ready' && loaded.data.reports.length === 0)) return null
  return (
    <section aria-labelledby="my-problems-title">
      <h2 id="my-problems-title">Problems you reported</h2>
      {loaded.status === 'error' ? (
        <ErrorState title="Unable to load your problem reports" onRetry={loaded.retry}>
          Check your connection and try again.
        </ErrorState>
      ) : (
        <ul className="rows" aria-label="Problems you reported" data-tour="my-problems">
          {loaded.data.reports.map((r) => (
            <li key={r.id}>
              <div className="rows__title">
                <span className="rows__wrap">{aboutText(r)}</span>
                <Status report={r} />
              </div>
              <p className="rows__source rows__wrap">{r.description}</p>
              <Ticket ticket={r.ticket} />
              <div className="rows__meta">
                <span>Sent {at(r.created_at)}</span>
                {r.closed_at && (
                  <span>
                    {closedText(r)}, {at(r.closed_at)}
                  </span>
                )}
              </div>
              {r.closed_note && <p className="settings__help">“{r.closed_note}”</p>}
            </li>
          ))}
        </ul>
      )}
    </section>
  )
}

const noAccess = 'You don’t have access to problem reports'

/** Admin → Problem reports (spec §13.5): what people reported, for helpdesk to look into and close. */
export function Problems() {
  const [params] = useSearchParams()
  const status = params.get('status') === 'closed' ? 'closed' : 'open'
  return (
    <main className="page">
      <h1>Problem reports</h1>
      <p className="page__hint">What people sent with Report a problem. A report whose ticket is closed closes by itself.</p>
      <nav className="tabs" aria-label="Reports by status" data-tour="problems-tabs">
        <Link to="/admin/problems" aria-current={status === 'open' ? 'page' : undefined}>
          Open
        </Link>
        <Link to="/admin/problems?status=closed" aria-current={status === 'closed' ? 'page' : undefined}>
          Closed
        </Link>
      </nav>
      <List key={status} status={status} />
    </main>
  )
}

function List({ status }: { status: 'open' | 'closed' }) {
  const loaded = useLoad(() => getJSON<{ reports: ProblemReport[] }>(`/api/admin/problem-reports?status=${status}`))
  if (loaded.status === 'loading') return <Skeleton label="Loading problem reports" lines={5} />
  if (loaded.status === 'error')
    return loaded.error.status === 403 ? (
      <ErrorState title={noAccess}>{loaded.error.detail || 'Reading them needs igloos.support_access.'}</ErrorState>
    ) : (
      <ErrorState title="Unable to load problem reports" onRetry={loaded.retry}>
        Check your connection and try again.
      </ErrorState>
    )
  const { reports } = loaded.data
  if (reports.length === 0) return status === 'open' ? <EmptyState title="No open reports">New ones appear here as people send them.</EmptyState> : <EmptyState title="No closed reports">Reports stay here for a while after they are closed.</EmptyState>
  return (
    <ul className="rows" aria-label="Problem reports" data-tour="problems-list">
      {reports.map((r) => (
        <li key={r.id}>
          <Link className="rows__title rows__wrap" to={`/admin/problems/${r.id}`}>
            {aboutText(r)} · {r.user.name}
          </Link>
          <p className="rows__source rows__wrap">{r.description}</p>
          <Ticket ticket={r.ticket} />
          <div className="rows__meta">
            <span>Sent {at(r.created_at)}</span>
            {r.closed_at && (
              <span>
                {closedText(r)}, {at(r.closed_at)}
              </span>
            )}
          </div>
        </li>
      ))}
    </ul>
  )
}

/** One report: what the person wrote, the diagnostics that came with it, and closing it. */
export function ProblemPage() {
  const { id = '' } = useParams()
  const loaded = useLoad(() => getJSON<ProblemReport>(`/api/admin/problem-reports/${id}`))
  const [closed, setClosed] = useState<ProblemReport>()
  const [closing, setClosing] = useState(false)
  const back = (
    <Link to="/admin/problems" className="page__back">
      Problem reports
    </Link>
  )
  if (loaded.status !== 'ready')
    return (
      <main className="page">
        {back}
        {loaded.status === 'loading' ? (
          <Skeleton label="Loading the report" lines={8} />
        ) : loaded.error.status === 403 ? (
          <ErrorState title={noAccess}>{loaded.error.detail || 'Reading them needs igloos.support_access.'}</ErrorState>
        ) : loaded.error.status === 404 ? (
          <ErrorState title="No such report">It may have been deleted when its time was up.</ErrorState>
        ) : (
          <ErrorState title="Unable to load the report" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        )}
      </main>
    )
  const r = { ...loaded.data, ...closed, diagnostics: loaded.data.diagnostics }
  return (
    <main className="page" data-tour="problem-page">
      {back}
      <div className="rows__title">
        <h1 className="rows__wrap">{`Problem with ${aboutText(r)}`}</h1>
        <Status report={r} />
      </div>
      <div className="rows__meta">
        <span>
          From {r.user.name}, {at(r.created_at)}
        </span>
        {r.closed_at && (
          <span>
            {closedText(r)}, {at(r.closed_at)}
          </span>
        )}
      </div>
      <Ticket ticket={r.ticket} />
      <p className="problem__text">{r.description}</p>
      {r.closed_note && <p className="settings__help">“{r.closed_note}”</p>}
      {r.status === 'open' && (
        <div>
          <Button variant="primary" onClick={() => setClosing(true)} data-tour="problem-close">
            Close report
          </Button>
        </div>
      )}
      <section aria-labelledby="diagnostics-title">
        <h2 id="diagnostics-title">Diagnostics</h2>
        {r.diagnostics ? <Diagnostics text={r.diagnostics} /> : <p className="page__hint">They were deleted after the days that Iglu keeps platform logs.</p>}
      </section>
      {closing && (
        <CloseReport
          report={r}
          onClose={() => setClosing(false)}
          onClosed={(done) => {
            setClosed(done)
            setClosing(false)
          }}
          onGone={() => {
            setClosing(false)
            loaded.retry()
          }}
        />
      )}
    </main>
  )
}

function CloseReport({ report, onClose, onClosed, onGone }: { report: ProblemReport; onClose: () => void; onClosed: (r: ProblemReport) => void; onGone: () => void }) {
  const formId = useId()
  const [note, setNote] = useState('')
  const [busy, setBusy] = useState(false)
  const [refused, setRefused] = useState('')
  const send = (e: FormEvent) => {
    e.preventDefault()
    setBusy(true)
    setRefused('')
    sendJSON<ProblemReport>('POST', `/api/admin/problem-reports/${report.id}/close`, note.trim() ? { note: note.trim() } : {}).then(onClosed, (err: unknown) => {
      // Someone else, or its ticket, closed it first: show that.
      if (err instanceof ApiError && err.status === 409) return onGone()
      setBusy(false)
      setRefused((err instanceof ApiError && err.detail) || 'Unable to close the report. Check your connection and try again.')
    })
  }
  return (
    <Dialog
      open
      onClose={onClose}
      title={`Close the report from ${report.user.name}`}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button type="submit" form={formId} variant="primary" loading={busy}>
            Close report
          </Button>
        </>
      }
    >
      <form id={formId} className="page__form" onSubmit={send}>
        <TextArea label="What you found or did" help={`${report.user.name} reads this. You can leave it empty.`} value={note} onChange={(e) => setNote(e.target.value)} rows={3} maxLength={1000} />
      </form>
      {refused && (
        <p className="notice notice--error" role="alert">
          {refused}
        </p>
      )}
    </Dialog>
  )
}
