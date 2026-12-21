import { useId, useState, type FormEvent } from 'react'
import { ApiError, sendJSON } from '../api/client'
import { Button, Dialog, Select, TextField } from '../components'
import { daysWords } from './accessView'
import { askable, modeText, type MySource } from './iglooDataView'

/**
 * Asking a source's owners for access (spec §8.4): the mode, why, and for
 * how long, up to what the rule allows. Named igloos get it once approved.
 */
export function AskForData({ source, igloos = [], onClose, onDone }: { source: MySource; igloos?: string[]; onClose: () => void; onDone: () => void }) {
  const formId = useId()
  const modes = askable(source)
  const [mode, setMode] = useState(modes[modes.length - 1])
  const option = source.options.find((o) => o.mode === mode && o.requires_approval !== 'none')
  const maxDays = option?.max_grant_days || 365
  const [days, setDays] = useState(String(maxDays))
  const [justification, setJustification] = useState('')
  const [asked, setAsked] = useState(false)
  const [busy, setBusy] = useState(false)
  const [refused, setRefused] = useState<{ field?: string; detail: string }>()
  const n = Number(days)
  const daysProblem = Number.isInteger(n) && n >= 1 && n <= maxDays ? undefined : `Enter 1 to ${daysWords(maxDays)}.`
  const why = justification.trim()
  const who = option?.requires_approval === 'owner_and_manager' ? 'The source’s owners and your manager' : 'The source’s owners'

  const send = (event: FormEvent) => {
    event.preventDefault()
    setAsked(true)
    setRefused(undefined)
    if (daysProblem || !why) return
    setBusy(true)
    sendJSON('POST', '/api/data-access-requests', { source: source.slug, mode, justification: why, days: n, igloos }).then(onDone, (error: unknown) => {
      setBusy(false)
      const { detail, details } = error instanceof ApiError ? error : new ApiError(0)
      setRefused({ field: typeof details.field === 'string' ? details.field : undefined, detail: detail || 'Unable to send the request. Check your connection and try again.' })
    })
  }

  return (
    <Dialog
      open
      onClose={onClose}
      title={`Ask for access to ${source.name}`}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button type="submit" form={formId} variant="primary" loading={busy} data-tour="ask-data-send">
            Send request
          </Button>
        </>
      }
    >
      {source.description && <p className="page__hint">{source.description}</p>}
      <form id={formId} className="page__form" onSubmit={send} noValidate>
        {modes.length > 1 && (
          <Select label="Access" value={mode} onChange={(e) => setMode(e.target.value as typeof mode)}>
            {modes.map((m) => (
              <option key={m} value={m}>
                {modeText(m)}
              </option>
            ))}
          </Select>
        )}
        <TextField
          label="Why you need it"
          help={`${who} read this when they decide.`}
          error={(asked && !why && 'Say why you need it.') || (refused?.field === 'justification' ? refused.detail : undefined)}
          value={justification}
          onChange={(e) => setJustification(e.target.value)}
          maxLength={1000}
          required
        />
        <TextField
          label="For how many days"
          help={`Up to ${daysWords(maxDays)}. It ends by itself.`}
          error={(asked && daysProblem) || (refused?.field === 'days' ? refused.detail : undefined)}
          value={days}
          onChange={(e) => setDays(e.target.value)}
          inputMode="numeric"
          required
        />
      </form>
      {refused && !['justification', 'days'].includes(refused.field ?? '') && (
        <p className="notice notice--error" role="alert">
          {refused.detail}
        </p>
      )}
    </Dialog>
  )
}
