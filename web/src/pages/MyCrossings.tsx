import { useId, useState, type FormEvent } from 'react'
import { ApiError, getJSON, sendJSON, type BarrierCrossing } from '../api/client'
import { Button, Dialog, ErrorState, Skeleton, TextField } from '../components'
import { CrossingRow } from './Barriers'
import { daysProblem } from './barrierView'
import { useLoad } from './useLoad'

/** Profile → wall crossings (spec §5.9): the crossings you are part of, and asking for one. */
export function MyCrossings() {
  const loaded = useLoad(() => getJSON<{ crossings: BarrierCrossing[] }>('/api/me/barrier-crossings'))
  const [asking, setAsking] = useState(false)
  const [sent, setSent] = useState(false)
  return (
    <section aria-labelledby="my-crossings-heading" data-tour="profile-crossings">
      <h2 id="my-crossings-heading">Information barriers</h2>
      <p className="settings__help">
        If your firm keeps your team apart from another, someone across that barrier is hidden from you. Ask for a wall crossing to work with them, or to reach
        one thing of theirs, for up to 30 days; compliance decides.
      </p>
      {loaded.status === 'loading' && <Skeleton label="Loading your crossings" lines={2} />}
      {loaded.status === 'error' && (
        <ErrorState title="Unable to load your crossings" onRetry={loaded.retry}>
          Check your connection and try again.
        </ErrorState>
      )}
      {loaded.status === 'ready' && loaded.data.crossings.length > 0 && (
        <ul className="rows" aria-label="Your crossings">
          {loaded.data.crossings.map((c) => (
            <CrossingRow key={c.id} crossing={c} />
          ))}
        </ul>
      )}
      {sent && (
        <p className="notice" role="status">
          Your request is with compliance. You’ll get a notice when they decide.
        </p>
      )}
      <div>
        <Button onClick={() => setAsking(true)} data-tour="profile-crossing-ask">
          Ask for a wall crossing
        </Button>
      </div>
      {asking && (
        <AskCrossing
          onClose={() => setAsking(false)}
          onSent={() => {
            setAsking(false)
            setSent(true)
            loaded.retry()
          }}
        />
      )}
    </section>
  )
}

function AskCrossing({ onClose, onSent }: { onClose: () => void; onSent: () => void }) {
  const formId = useId()
  const [form, setForm] = useState({ counterpart: '', reason: '', days: '14' })
  const [problems, setProblems] = useState<Partial<Record<keyof typeof form, string>>>({})
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string>()
  const set = (part: Partial<typeof form>) => setForm({ ...form, ...part })
  const submit = (e: FormEvent) => {
    e.preventDefault()
    const p: typeof problems = {}
    if (!form.counterpart.trim()) p.counterpart = 'Give an email address, a sign-in name or a link.'
    if (!form.reason.trim()) p.reason = 'Say why you need it.'
    const days = daysProblem(form.days)
    if (days) p.days = days
    setProblems(p)
    if (Object.keys(p).length > 0) return
    setBusy(true)
    setError(undefined)
    sendJSON('POST', '/api/me/barrier-crossings', { counterpart: form.counterpart.trim(), reason: form.reason.trim(), days: Number(form.days) }).then(onSent, (err: unknown) => {
      setBusy(false)
      setError(err instanceof ApiError && err.detail ? err.detail : 'Unable to send the request. Check your connection and try again.')
    })
  }
  return (
    <Dialog
      open
      onClose={onClose}
      title="Ask for a wall crossing"
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button type="submit" form={formId} variant="primary" loading={busy} data-tour="profile-crossing-send">
            Send request
          </Button>
        </>
      }
    >
      <form id={formId} className="page__form" onSubmit={submit} noValidate>
        <TextField
          label="Who or what you need"
          value={form.counterpart}
          maxLength={2000}
          autoComplete="off"
          spellCheck={false}
          help="A person’s email address or sign-in name, to work with them. Or the link to one igloo, hosted site or project, to reach only that."
          error={problems.counterpart}
          onChange={(e) => set({ counterpart: e.target.value })}
          required
        />
        <TextField label="Why" value={form.reason} maxLength={1000} error={problems.reason} onChange={(e) => set({ reason: e.target.value })} required />
        <TextField label="For how many days" type="number" min={1} max={30} value={form.days} error={problems.days} onChange={(e) => set({ days: e.target.value })} required />
      </form>
      {error && (
        <p className="notice notice--error" role="alert">
          {error}
        </p>
      )}
    </Dialog>
  )
}
