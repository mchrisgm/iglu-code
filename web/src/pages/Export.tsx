import { useId, useState, type FormEvent } from 'react'
import { Link } from 'react-router'
import { ApiError, getJSON, sendJSON } from '../api/client'
import type { components } from '../api/schema'
import { Button, Checkbox, Dialog, ErrorState, Skeleton, TextArea } from '../components'
import { StepUp } from './StepUp'
import { useLoad } from './useLoad'
import './dashboard.css'

type Choices = components['schemas']['ExportChoices']
type Folder = NonNullable<components['schemas']['ExportWork']['without']>[number]
type Scope = 'work' | 'full'

const remakable: [Folder, string][] = [
  ['node_modules', 'Node.js packages'],
  ['.venv', 'Python environments'],
  ['__pycache__', 'Compiled Python files'],
]

type Props = {
  igloo: { id: string; name: string }
  /** The owner's name, when the igloo is someone else's. */
  owner?: string
  onClose: () => void
}

/** Takes an igloo's work folder out of it or, for an admin, the whole igloo (spec §25.3). */
export function ExportIgloo({ igloo, owner, onClose }: Props) {
  const loaded = useLoad(() => getJSON<Choices>(`/api/igloos/${igloo.id}/export`))
  const [started, setStarted] = useState<Scope>()
  const [signIn, setSignIn] = useState(false)
  const choices = loaded.status === 'ready' ? loaded.data : undefined
  const filling = !started && !!choices && (choices.may || !!choices.full)
  return (
    <>
      <Dialog open onClose={onClose} title={`Export ${igloo.name}`} footer={filling ? undefined : <Button onClick={onClose}>Close</Button>}>
        {loaded.status === 'loading' && <Skeleton label="Checking whether it can be exported" lines={4} />}
        {loaded.status === 'error' && (
          <ErrorState title={`Can’t export ${igloo.name} now`} onRetry={loaded.retry}>
            {loaded.error.detail || 'Check your connection and try again.'}
          </ErrorState>
        )}
        {started === 'work' && (
          <p className="notice" role="status">
            Iglu is packing the files. {choices?.as_admin ? 'You get a notice when they are ready.' : 'An approver looks at the list next, and you get a notice when they decide.'} Follow it under <Link to="/downloads">Downloads</Link>.
          </p>
        )}
        {started === 'full' && (
          <p className="notice" role="status">
            The disk of {igloo.name} is being copied. You get a notice when that is done. Follow it under <Link to="/admin/exports">Admin → Exports</Link>.
          </p>
        )}
        {filling && <ExportForm igloo={igloo} owner={owner} choices={choices} onCancel={onClose} onStepUp={() => setSignIn(true)} onStarted={setStarted} />}
        {choices && !filling && !started && (
          <p className="notice" data-tour="export-refused">
            {choices.why}
          </p>
        )}
      </Dialog>
      {signIn && <StepUp open onClose={() => setSignIn(false)} />}
    </>
  )
}

type FormProps = {
  igloo: Props['igloo']
  owner?: string
  choices: Choices
  onCancel: () => void
  onStepUp: () => void
  onStarted: (what: Scope) => void
}

function ExportForm({ igloo, owner, choices, onCancel, onStepUp, onStarted }: FormProps) {
  const id = useId()
  const [scope, setScope] = useState<Scope>(choices.may ? 'work' : 'full')
  const [without, setWithout] = useState<Folder[]>(remakable.map(([name]) => name))
  const [reason, setReason] = useState('')
  const [sending, setSending] = useState(false)
  const [problem, setProblem] = useState('')
  const full = scope === 'full' ? choices.full : undefined
  const refused = full ? !full.may && full.why : !choices.may && choices.why
  const start = (e: FormEvent) => {
    e.preventDefault()
    setSending(true)
    setProblem('')
    const text = reason.trim()
    const sent = full
      ? sendJSON('POST', `/api/admin/igloos/${igloo.id}/full-export`, { reason: text })
      : sendJSON('POST', choices.as_admin ? `/api/admin/igloos/${igloo.id}/export` : `/api/igloos/${igloo.id}/export`, { reason: text, without })
    sent.then(
      () => onStarted(scope),
      (err: ApiError) => {
        setSending(false)
        if (err.code === 'step_up_required') return onStepUp()
        setProblem(err.detail || 'Unable to export the igloo. Check your connection and try again.')
      },
    )
  }
  const scopes: [Scope, string, string][] = [
    ['work', 'Work folder', 'One file to download, once.'],
    ['full', 'Whole igloo', 'A copy of its disk on the export storage, to import as a new igloo.'],
  ]
  const told = owner ? `${owner} is told, with your reason.` : ''
  return (
    <form className="new-igloo__group" onSubmit={start} data-tour="export-form">
      {choices.full && (
        <fieldset className="finish__jobs" data-tour="export-scope">
          <legend>What to export</legend>
          {scopes.map(([value, label, note]) => (
            <div className="check" key={value}>
              <input id={`${id}-${value}`} type="radio" className="check__box" name={id} checked={scope === value} onChange={() => setScope(value)} aria-describedby={`${id}-${value}-note`} />
              <label className="check__label" htmlFor={`${id}-${value}`}>
                {label}
              </label>
              <p id={`${id}-${value}-note`} className="check__note">
                {note}
              </p>
            </div>
          ))}
        </fieldset>
      )}
      {refused ? (
        <p className="notice" data-tour="export-refused">
          {refused}
        </p>
      ) : (
        <>
          {full ? (
            <p>
              Secrets and network drives are not in the copy. {full.stops && `${igloo.name} is stopped while its disk is copied, and then starts again. `}
              {told}
            </p>
          ) : (
            <p>
              Iglu packs the work folder into one file. File types that may not leave the igloo are left out. {choices.as_admin ? `Only you can download it. ${told}` : 'An approver reads the list of files before you can download it.'}
            </p>
          )}
          {!full && (
            <fieldset className="finish__jobs" data-tour="export-without">
              <legend>Leave out what can be made again</legend>
              {remakable.map(([name, note]) => (
                <Checkbox key={name} label={name} note={note} checked={without.includes(name)} onChange={(e) => setWithout(e.target.checked ? [...without, name] : without.filter((w) => w !== name))} />
              ))}
            </fieldset>
          )}
          <TextArea label={choices.as_admin || full ? 'Reason' : 'Why you need it'} rows={2} value={reason} maxLength={2000} required onChange={(e) => setReason(e.target.value)} />
        </>
      )}
      {problem && (
        <p className="notice notice--error" role="alert">
          {problem}
        </p>
      )}
      <div className="page__actions">
        <Button type="button" onClick={onCancel}>
          Cancel
        </Button>
        <Button variant="primary" type="submit" loading={sending} disabled={!!refused || !reason.trim()}>
          {full ? 'Export igloo' : choices.as_admin ? 'Export work folder' : 'Ask to export'}
        </Button>
      </div>
    </form>
  )
}
