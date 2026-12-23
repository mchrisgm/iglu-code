import { useId, useState, type FormEvent } from 'react'
import { ApiError, getJSON, sendJSON, sendOnce } from '../api/client'
import { Button, Dialog, ErrorState, Skeleton, TextArea, TextField } from '../components'
import { CopyFrom } from './CopyFrom'
import { copyName, stopFor, type DuplicateChoices } from './duplicateView'
import type { Igloo } from './iglooView'
import { NewIgloo } from './NewIgloo'
import { StepUp } from './StepUp'
import { useLoad } from './useLoad'

type Props = {
  igloo: { id: string; name: string }
  /** The owner's name, when the igloo is someone else's. */
  owner?: string
  /** Names the copy may not have. */
  taken?: string[]
  onClose: () => void
  onCreated: (copy: Igloo) => void
}

/**
 * Duplicate (spec §25.1): the new-igloo dialog filled in from one's own
 * igloo, a request when the policies ask for an approval, or an admin's
 * short form with a reason.
 */
export function Duplicate({ igloo, owner, taken = [], onClose, onCreated }: Props) {
  const loaded = useLoad(() => Promise.all([getJSON<Igloo>(`/api/igloos/${igloo.id}`), getJSON<DuplicateChoices>(`/api/igloos/${igloo.id}/duplicate`)]))
  const [asked, setAsked] = useState(false)
  const [made, setMade] = useState<Igloo>()
  const [signIn, setSignIn] = useState(false)
  if (loaded.status === 'ready' && loaded.data[1].may && !loaded.data[1].as_admin) {
    return <NewIgloo copy={{ igloo: loaded.data[0], choices: loaded.data[1] }} taken={taken} onClose={onClose} onCreated={onCreated} />
  }
  const close = <Button onClick={onClose}>Close</Button>
  const [source, choices] = loaded.status === 'ready' ? loaded.data : []
  const asking = !asked && choices?.code === 'approval_needed'
  const filling = !made && choices?.may
  return (
    <>
      <Dialog open onClose={onClose} title={`Duplicate ${igloo.name}`} footer={asking || filling ? undefined : close}>
        {loaded.status === 'loading' && <Skeleton label="Checking what can be copied" lines={4} />}
        {loaded.status === 'error' && (
          <ErrorState title={`Can’t duplicate ${igloo.name} now`} onRetry={loaded.retry}>
            {loaded.error.detail || 'Check your connection and try again.'}
          </ErrorState>
        )}
        {asking && <AskToDuplicate igloo={igloo} onCancel={onClose} onAsked={() => setAsked(true)} />}
        {asked && (
          <p className="notice" role="status">
            Sent to your approvers. You’ll get a notice when they decide. Their yes is good for one copy within 7 days.
          </p>
        )}
        {made && (
          <p className="notice" role="status">
            {made.name} is being made{owner ? `. It belongs to ${owner}, who has been told` : ''}.
          </p>
        )}
        {filling && source && (
          <DuplicateAsAdmin
            igloo={source}
            owner={owner}
            choices={choices}
            taken={taken}
            onCancel={onClose}
            onStepUp={() => setSignIn(true)}
            onMade={(copy) => {
              setMade(copy)
              onCreated(copy)
            }}
          />
        )}
        {choices && !choices.may && !asking && !asked && (
          <p className="notice" data-tour="duplicate-refused">
            {choices.why}
          </p>
        )}
      </Dialog>
      {signIn && <StepUp open onClose={() => setSignIn(false)} />}
    </>
  )
}

/** Asks an approver for leave to duplicate one's igloo once. */
function AskToDuplicate({ igloo, onCancel, onAsked }: { igloo: { id: string; name: string }; onCancel: () => void; onAsked: () => void }) {
  const [reason, setReason] = useState('')
  const [sending, setSending] = useState(false)
  const [problem, setProblem] = useState('')
  const ask = (e: FormEvent) => {
    e.preventDefault()
    setSending(true)
    setProblem('')
    sendJSON('POST', `/api/igloos/${igloo.id}/duplicate-request`, { reason: reason.trim() }).then(onAsked, (err: ApiError) => {
      setSending(false)
      setProblem(err.detail || 'Unable to ask. Check your connection and try again.')
    })
  }
  return (
    <form className="new-igloo__group" onSubmit={ask} data-tour="duplicate-ask">
      <p>Your policies ask for an approval each time you duplicate an igloo. Say why you need the copy; an approver reads it.</p>
      <TextArea label="Why you need a copy" rows={3} value={reason} maxLength={2000} required onChange={(e) => setReason(e.target.value)} />
      <Problem text={problem} />
      <div className="page__actions">
        <Button type="button" onClick={onCancel}>
          Cancel
        </Button>
        <Button variant="primary" type="submit" loading={sending} disabled={!reason.trim()}>
          Ask for approval
        </Button>
      </div>
    </form>
  )
}

type AdminProps = {
  igloo: Igloo
  owner?: string
  choices: DuplicateChoices
  taken: string[]
  onCancel: () => void
  onStepUp: () => void
  onMade: (copy: Igloo) => void
}

/** An admin duplicates an igloo for its owner, with the settings that igloo has and a reason. */
function DuplicateAsAdmin({ igloo, owner, choices, taken, onCancel, onStepUp, onMade }: AdminProps) {
  const formId = useId()
  const [name, setName] = useState(copyName(igloo.name, [...taken, igloo.name]))
  const [source, setSource] = useState('')
  const [stop, setStop] = useState(false)
  const [jobs, setJobs] = useState(false)
  const [reason, setReason] = useState('')
  const [sending, setSending] = useState(false)
  const [problem, setProblem] = useState<{ name?: string; other?: string }>({})
  const [send] = useState(sendOnce)
  const stops = stopFor(choices, igloo.status, source)
  const create = (e: FormEvent) => {
    e.preventDefault()
    setSending(true)
    setProblem({})
    const body = { name, save_point: source || undefined, stop: stops === 'must' || (stops === 'ask' && stop), copy_jobs: jobs, reason: reason.trim() }
    send<Igloo>('POST', `/api/igloos/${igloo.id}/duplicate`, body).then(onMade, (err: ApiError) => {
      setSending(false)
      if (err.code === 'step_up_required') return onStepUp()
      const full = owner && { igloo_limit: `${owner} has as many igloos as they may.`, running_limit: `${owner} has as many running igloos as they may.` }[err.code]
      setProblem(err.code === 'name_taken' || err.code === 'bad_name' ? { name: err.detail } : { other: full || err.detail || 'Unable to duplicate the igloo. Check your connection and try again.' })
    })
  }
  const cut = choices.adjusted.length
  return (
    <form id={formId} className="new-igloo__group" onSubmit={create} data-tour="duplicate-admin">
      <p>
        {owner ? `The copy belongs to ${owner} and counts against their limits. They are told, with your reason.` : 'Your policies let only admins duplicate, so say why. It is recorded.'}
      </p>
      <TextField label="Name" value={name} onChange={(e) => setName(e.target.value)} error={problem.name} maxLength={64} autoComplete="off" spellCheck={false} required />
      <CopyFrom
        igloo={igloo}
        choices={choices}
        source={source}
        onSource={setSource}
        stop={stop}
        onStop={setStop}
        jobs={jobs}
        onJobs={setJobs}
        adjusted={cut > 0 ? `${cut} ${cut === 1 ? 'setting is' : 'settings are'} not as in the original, because of what the owner’s policies allow now.` : ''}
      />
      <TextArea label="Reason" rows={2} value={reason} maxLength={2000} required onChange={(e) => setReason(e.target.value)} />
      <Problem text={problem.other} />
      <div className="page__actions">
        <Button type="button" onClick={onCancel}>
          Cancel
        </Button>
        <Button variant="primary" type="submit" loading={sending} disabled={!reason.trim() || !name}>
          Duplicate igloo
        </Button>
      </div>
    </form>
  )
}

const Problem = ({ text }: { text?: string }) =>
  text ? (
    <p className="notice notice--error" role="alert">
      {text}
    </p>
  ) : null
