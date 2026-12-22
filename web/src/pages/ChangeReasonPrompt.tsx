import { useEffect, useRef, useState, type FormEvent } from 'react'
import { useNavigate } from 'react-router'
import { handleChangeApproval, type ChangeReason } from '../api/client'
import { Button, Checkbox, Dialog, TextField } from '../components'

/**
 * Asks for the reason a change needs before a second person reads it, and
 * for an admin whether it applies now as an emergency (spec §13.1). Every
 * editor gets it without code of its own: the API client asks when the
 * server answers that a reason is needed, and a change sent for approval
 * opens its request.
 */
export function ChangeReasonPrompt({ emergencyAllowed }: { emergencyAllowed: boolean }) {
  const navigate = useNavigate()
  const [open, setOpen] = useState(false)
  const [reason, setReason] = useState('')
  const [emergency, setEmergency] = useState(false)
  const [possible, setPossible] = useState(true)
  const answer = useRef<(given: ChangeReason | undefined) => void>(undefined)
  useEffect(
    () =>
      handleChangeApproval(
        (canBeEmergency) =>
          new Promise((resolve) => {
            answer.current = resolve
            setPossible(canBeEmergency)
            setReason('')
            setEmergency(false)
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
  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (reason.trim()) close({ reason: reason.trim(), emergency })
  }
  return (
    <Dialog
      open={open}
      onClose={() => close(undefined)}
      title="Why this change?"
      footer={
        <>
          <Button onClick={() => close(undefined)}>Cancel</Button>
          <Button variant="primary" type="submit" form="change-reason" disabled={!reason.trim()} data-tour="change-reason-send">
            {emergency ? 'Apply now' : 'Send for approval'}
          </Button>
        </>
      }
    >
      <form id="change-reason" onSubmit={submit}>
        <p>A second approver reads your reason before the change applies.</p>
        <TextField label="Reason" value={reason} maxLength={1000} onChange={(e) => setReason(e.target.value)} required autoFocus data-tour="change-reason" />
        {emergencyAllowed && possible && (
          <Checkbox
            label="Emergency, apply now"
            note="It applies at once and is flagged in red. Another approver must review it within a day."
            checked={emergency}
            onChange={(e) => setEmergency(e.target.checked)}
            data-tour="change-emergency"
          />
        )}
      </form>
    </Dialog>
  )
}
