import { useId, useState, type FormEvent } from 'react'
import { Link } from 'react-router'
import { ApiError, getJSON, sendJSON } from '../api/client'
import { Button, Dialog, ErrorState, Select, Skeleton, TextArea } from '../components'
import type { Igloo } from './iglooView'
import type { ProblemReport } from './problemView'
import { useLoad } from './useLoad'

const start = (igloo: string) => sendJSON<ProblemReport>('POST', '/api/me/problem-reports', igloo ? { igloo_id: igloo } : {})

/**
 * Report a problem (spec §13.5), in two steps on one screen: Iglu gathers the
 * diagnostics, and the person reads them and says what is wrong before
 * anything is sent.
 */
export function ReportProblem({ igloo: first = '', onClose }: { igloo?: string; onClose: () => void }) {
  const formId = useId()
  const [igloo, setIgloo] = useState(first)
  const [text, setText] = useState('')
  const [asked, setAsked] = useState(false)
  const [busy, setBusy] = useState(false)
  const [refused, setRefused] = useState('')
  const [sent, setSent] = useState<ProblemReport>()
  const mine = useLoad(() => getJSON<{ igloos: Igloo[] }>('/api/igloos'))
  const draft = useLoad(() =>
    start(igloo).catch((err: unknown) => {
      if (!igloo || !(err instanceof ApiError) || err.status !== 404) throw err
      setIgloo('') // someone else's igloo, or one that is gone
      return start('')
    }),
  )
  const choose = (id: string) => {
    setIgloo(id)
    draft.retry()
  }
  const send = (e: FormEvent) => {
    e.preventDefault()
    setAsked(true)
    setRefused('')
    if (draft.status !== 'ready' || !text.trim()) return
    setBusy(true)
    sendJSON<ProblemReport>('POST', `/api/me/problem-reports/${draft.data.id}/send`, { description: text.trim() }).then(setSent, (err: unknown) => {
      setBusy(false)
      // Reporting from another tab replaced this draft: gather it again, and keep what was written.
      if (err instanceof ApiError && err.status === 404) {
        setRefused('The diagnostics were gathered again. Look at them, then send the report.')
        draft.retry()
        return
      }
      setRefused((err instanceof ApiError && err.detail) || 'Unable to send the report. Check your connection and try again.')
    })
  }
  if (sent)
    return (
      <Dialog
        open
        onClose={onClose}
        title="Report sent"
        footer={
          <Button variant="primary" onClick={onClose}>
            Done
          </Button>
        }
      >
        <p role="status" data-tour="report-sent">
          {sent.ticket ? 'It becomes a ticket in your firm’s ticketing tool.' : 'Helpdesk has it.'} You’ll get a notice when it is closed.
        </p>
        <p>
          <Link to="/requests" onClick={onClose}>
            Your problem reports
          </Link>
        </p>
      </Dialog>
    )
  return (
    <Dialog
      open
      onClose={onClose}
      title="Report a problem"
      size="large"
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button type="submit" form={formId} variant="primary" loading={busy} disabled={draft.status !== 'ready'} data-tour="report-send">
            Send report
          </Button>
        </>
      }
    >
      <form id={formId} className="page__form" onSubmit={send} noValidate data-tour="report-problem">
        <Select label="About" value={igloo} disabled={draft.status === 'loading' || busy} onChange={(e) => choose(e.target.value)}>
          <option value="">Iglu itself</option>
          {mine.status === 'ready'
            ? mine.data.igloos.map((i) => (
                <option key={i.id} value={i.id}>
                  {i.name}
                </option>
              ))
            : first && <option value={first}>This igloo</option>}
        </Select>
        <TextArea
          label="What went wrong"
          help="What you did, what you expected and what happened instead. Leave out passwords and client data."
          error={asked && !text.trim() ? 'Say what went wrong.' : undefined}
          value={text}
          onChange={(e) => setText(e.target.value)}
          rows={4}
          maxLength={4000}
          required
        />
      </form>
      {refused && (
        <p className="notice notice--error" role="alert">
          {refused}
        </p>
      )}
      <section aria-labelledby={`${formId}-sent`}>
        <h3 id={`${formId}-sent`}>What is sent with it</h3>
        <p className="page__hint">Exactly this text. It holds no file contents, secrets or commands.</p>
        {draft.status === 'loading' && <Skeleton label="Gathering the diagnostics" lines={6} />}
        {draft.status === 'error' && (
          <ErrorState title="Unable to gather the diagnostics" onRetry={draft.retry}>
            {(draft.error.status && draft.error.detail) || 'Check your connection and try again.'}
          </ErrorState>
        )}
        {draft.status === 'ready' && <Diagnostics text={draft.data.diagnostics ?? ''} />}
      </section>
    </Dialog>
  )
}

/** A report's diagnostics as they were sent. */
export function Diagnostics({ text }: { text: string }) {
  return (
    <figure className="filepreview diagnostics" data-tour="report-diagnostics">
      <pre tabIndex={0} aria-label="Diagnostics">
        {text}
      </pre>
    </figure>
  )
}
