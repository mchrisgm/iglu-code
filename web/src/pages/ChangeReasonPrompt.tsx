import { useEffect, useRef, useState, type FormEvent } from 'react'
import { useNavigate } from 'react-router'
import { handleChangeApproval, type ChangeQuestion, type ChangeReason } from '../api/client'
import { Button, Checkbox, Dialog, TextField } from '../components'

/**
 * Asks for the reason a change needs before a second person reads it, and
 * for an admin whether it applies now as an emergency (spec §13.1), under
 * which ServiceNow change where the firm asks for one (§13.5). Every
 * editor gets it without code of its own: the API client asks when the
 * server answers that a reason is needed, and a change sent for approval
 * opens its request.
 */
export function ChangeReasonPrompt({ emergencyAllowed }: { emergencyAllowed: boolean }) {
  const navigate = useNavigate()
  const [open, setOpen] = useState(false)
  const [reason, setReason] = useState('')
  const [emergency, setEmergency] = useState(false)
  const [number, setNumber] = useState('')
  const [asked, setAsked] = useState<ChangeQuestion>()
  const answer = useRef<(given: ChangeReason | undefined) => void>(undefined)
  useEffect(
    () =>
      handleChangeApproval(
        (question) =>
          new Promise((resolve) => {
            answer.current = resolve
            const given = question.refused?.given
            setAsked(question)
            setReason(given?.reason ?? '')
            setEmergency(given?.emergency ?? false)
            setNumber(given?.changeNumber ?? '')
            setOpen(true)
          }),
        (id) => navigate(id ? `/admin/changes/${id}` : '/admin/changes?queue=mine', { state: { notice: 'Sent for approval. It applies when a second approver approves it.', unguarded: true } }),
      ),
    [navigate],
  )
  const close = (given: ChangeReason | undefined) => {
    setOpen(false)
    answer.current?.(given)
    answer.current = undefined
  }
  const numbered = emergency && asked?.changeNumber
  const ready = reason.trim() && (!numbered || number.trim())
  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (ready) close({ reason: reason.trim(), emergency, changeNumber: numbered ? number.trim() : undefined })
  }
  return (
    <Dialog
      open={open}
      onClose={() => close(undefined)}
      title="Why this change?"
      footer={
        <>
          <Button onClick={() => close(undefined)}>Cancel</Button>
          <Button variant="primary" type="submit" form="change-reason" disabled={!ready} data-tour="change-reason-send">
            {emergency ? 'Apply now' : 'Send for approval'}
          </Button>
        </>
      }
    >
      <form id="change-reason" onSubmit={submit}>
        <p>A second approver reads your reason before the change applies.</p>
        <TextField label="Reason" value={reason} maxLength={1000} onChange={(e) => setReason(e.target.value)} required autoFocus={!asked?.refused} data-tour="change-reason" />
        {emergencyAllowed && asked?.emergency !== false && (
          <Checkbox
            label="Emergency, apply now"
            note="It applies at once and is flagged in red. Another approver must review it within a day."
            checked={emergency}
            onChange={(e) => setEmergency(e.target.checked)}
            data-tour="change-emergency"
          />
        )}
        {numbered && (
          <TextField
            label="ServiceNow change number"
            help="The open change this emergency is part of. Iglu looks it up."
            placeholder="CHG0030001"
            value={number}
            maxLength={40}
            onChange={(e) => setNumber(e.target.value)}
            error={asked.refused?.given.changeNumber === number.trim() ? asked.refused.why : undefined}
            required
            autoFocus
            data-tour="change-number"
          />
        )}
      </form>
    </Dialog>
  )
}
