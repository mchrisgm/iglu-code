import { useState, type FormEvent } from 'react'
import { useNavigate } from 'react-router'
import { ApiError, sendJSON } from '../api/client'
import { Button, Checkbox, Select, TextField } from '../components'
import type { LiveIgloo } from './liveView'
import type { SharedView } from './sharedView'

const times = [15, 30, 60, 120]
const timeText = (m: number) => (m < 60 ? `${m} minutes` : m === 60 ? '1 hour' : `${m / 60} hours`)

type Props = {
  igloo: LiveIgloo
  /** Whether to offer the workspace too: only an admin of the whole organisation may ask for it. */
  workspace: boolean
  /** Whether to offer not telling the owner: only a security investigator may. */
  secret: boolean
  onClose: () => void
  onSignIn: () => void
  /** The request went to a second admin. */
  onSent: () => void
}

/** Asks for timed access to someone's igloo, with a reason (spec §20): its files at once, its workspace once a second admin approves. */
export function SupportForm({ igloo: ig, workspace, secret, onClose, onSignIn, onSent }: Props) {
  const navigate = useNavigate()
  const [level, setLevel] = useState<SharedView['level']>('view')
  const [minutes, setMinutes] = useState(30)
  const [reason, setReason] = useState('')
  const [quiet, setQuiet] = useState(false)
  const [busy, setBusy] = useState(false)
  const [failed, setFailed] = useState('')
  const [short, setShort] = useState(false)
  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (reason.trim().length < 10) return setShort(true)
    setBusy(true)
    setFailed('')
    // The second admin sees the same reason, so it is not asked for twice.
    const headers = level === 'workspace' ? { 'Iglu-Change-Reason': encodeURIComponent(reason.trim()) } : undefined
    sendJSON<SharedView>('POST', `/api/admin/igloos/${ig.id}/support-access`, { level, minutes, reason: reason.trim(), security_investigation: quiet }, headers).then(
      (v) => navigate(`/shared/${v.id}`),
      (err: unknown) => {
        setBusy(false)
        const { code, detail } = err instanceof ApiError ? err : new ApiError(0)
        if (code === 'step_up_required') onSignIn()
        else if (code === 'change_proposed') onSent()
        else setFailed(detail || 'Unable to start the support access. Check your connection and try again.')
      },
    )
  }
  return (
    <form className="live-drawer__confirm" aria-labelledby="live-support" onSubmit={submit} noValidate data-tour="live-support-form">
      <h3 id="live-support">Support access to {ig.name}</h3>
      <p>
        {level === 'view' ? `You can look at the files in its work folder, read only. ` : `You can open its apps and change its files as ${ig.owner} can, once a second admin approves. `}
        {quiet ? `${ig.owner} is not told.` : `${ig.owner} is told, with your name and reason.`} The audit log records {level === 'view' ? 'each file you open' : 'when you open each app'}.
      </p>
      {quiet && level === 'workspace' && <p className="page__hint">The igloo’s owner can list its running programs, and so see that a second editor or terminal is open. Looking at files opens no program there.</p>}
      {workspace && (
        <Select label="Access" value={level} onChange={(e) => setLevel(e.target.value as SharedView['level'])}>
          <option value="view">Its files, read only</option>
          <option value="workspace">Its workspace, after a second admin approves</option>
        </Select>
      )}
      <Select label="For" value={minutes} onChange={(e) => setMinutes(Number(e.target.value))}>
        {times.map((m) => (
          <option key={m} value={m}>
            {timeText(m)}
          </option>
        ))}
      </Select>
      <TextField label="Reason" value={reason} maxLength={500} required error={short ? 'Give a reason of at least 10 characters.' : undefined} help="At least 10 characters, for example a ticket number and what you look for." onChange={(e) => {
          setReason(e.target.value)
          setShort(false)
        }} autoComplete="off" />
      {secret && <Checkbox label="Security investigation: don’t tell the owner" checked={quiet} onChange={(e) => setQuiet(e.target.checked)} />}
      {failed && (
        <p className="notice notice--error" role="alert">
          {failed}
        </p>
      )}
      <div className="page__actions">
        <Button type="button" onClick={onClose}>
          Cancel
        </Button>
        <Button variant="primary" type="submit" loading={busy}>
          {level === 'view' ? 'Look at the files' : 'Ask for approval'}
        </Button>
      </div>
    </form>
  )
}
