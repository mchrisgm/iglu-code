import { useEffect, useState, type FormEvent } from 'react'
import { Link } from 'react-router'
import { getJSON, sendOnce, type ApiError } from '../api/client'
import { Button, Checkbox, Dialog, ErrorState, Select, Skeleton, TextArea, TextField } from '../components'
import type { Igloo } from './iglooView'
import { Locked } from './Locked'
import './new-igloo.css'
import { nextSaves, problemField, publishWord, type PublishTemplateChoices, type TemplatePublish } from './teamTemplateView'
import { emitTutorialEvent } from './tutorialBus'
import { useLoad } from './useLoad'

type Props = { igloo: Pick<Igloo, 'id' | 'name' | 'workspace_kind'>; onClose: () => void }

/** Save as team template (spec §12.16): what the template is called, who gets it and what stays in it. */
export function SaveAsTemplate({ igloo, onClose }: Props) {
  const loaded = useLoad(() => getJSON<PublishTemplateChoices>(`/api/igloos/${igloo.id}/publish-template`))
  const [begun, setBegun] = useState<TemplatePublish>()
  useEffect(() => emitTutorialEvent({ event: 'dialog.opened', data: { dialog: 'save-as-template' } }), [])
  const choices = loaded.status === 'ready' ? loaded.data : undefined
  const filling = !begun && choices?.may
  return (
    <Dialog open onClose={onClose} title={`Save ${igloo.name} as a team template`} footer={filling ? undefined : <Button onClick={onClose}>Close</Button>}>
      {loaded.status === 'loading' && <Skeleton label="Checking whether it can be a team template" lines={4} />}
      {loaded.status === 'error' && (
        <ErrorState title={`Can’t save ${igloo.name} as a template now`} onRetry={loaded.retry}>
          {loaded.error.detail || 'Check your connection and try again.'}
        </ErrorState>
      )}
      {begun && (
        <p className="notice" role="status" data-tour="save-template-begun">
          Iglu is making {begun.name} from a copy. {igloo.name} itself stays as it is. You’ll get a notice when it is done. <Link to={`/team-templates?publish=${begun.id}`}>See how far it is</Link>
        </p>
      )}
      {filling && <TemplateForm igloo={igloo} choices={choices} onCancel={onClose} onBegun={setBegun} />}
      {choices && !choices.may && !begun && (
        <div className="new-igloo__group" data-tour="save-template-refused">
          <p className="notice">
            {choices.why}
            {choices.publish && (
              <>
                {' '}
                {publishWord[choices.publish.status].word}. <Link to={`/team-templates?publish=${choices.publish.id}`}>See how far it is</Link>
              </>
            )}
          </p>
          <Locked tutorials={choices.locked_tutorials} />
        </div>
      )}
    </Dialog>
  )
}

type FormProps = { igloo: Props['igloo']; choices: PublishTemplateChoices; onCancel: () => void; onBegun: (p: TemplatePublish) => void }

function TemplateForm({ igloo, choices, onCancel, onBegun }: FormProps) {
  const [template, setTemplate] = useState('')
  const [name, setName] = useState('')
  const [description, setDescription] = useState('')
  const [group, setGroup] = useState(choices.groups.length === 1 ? choices.groups[0].id : '')
  const [others, setOthers] = useState<string[]>([])
  const [note, setNote] = useState('')
  const [keepWork, setKeepWork] = useState(false)
  const [sending, setSending] = useState(false)
  const [problem, setProblem] = useState<{ at: ReturnType<typeof problemField>; text: string }>()
  const [send] = useState(sendOnce)
  const next = choices.templates.find((t) => t.id === template)
  const full = !next && choices.used >= choices.max
  const owner = choices.groups.find((g) => g.id === group)?.name
  const save = (e: FormEvent) => {
    e.preventDefault()
    setSending(true)
    setProblem(undefined)
    const fresh = { name: name.trim(), group, groups: [group, ...others.filter((g) => g !== group)] }
    const body = { ...(next ? { template } : fresh), description: description.trim(), note: note.trim(), keep_work: keepWork }
    send<TemplatePublish>('POST', `/api/igloos/${igloo.id}/publish-template`, body).then(onBegun, (err: ApiError) => {
      setSending(false)
      setProblem({ at: problemField(err.code), text: err.detail || 'Unable to save it as a template. Check your connection and try again.' })
    })
  }
  // A next version has no name or groups to choose, so everything about it is said at the end.
  const at = (field: ReturnType<typeof problemField>) => ((next ? 'other' : problem?.at) === field ? problem?.text : undefined)
  const rest = group ? choices.groups.filter((g) => g.id !== group) : []
  return (
    <form className="new-igloo__group" onSubmit={save} data-tour="save-template-form">
      <p>Colleagues make their own igloos from it, with the tools you installed. It is based on {choices.based_on}.</p>
      {choices.templates.length > 0 && (
        <Select label="Save it as" value={template} onChange={(e) => (setProblem(undefined), setTemplate(e.target.value))} data-tour="save-template-as">
          {nextSaves(choices.templates).map((o) => (
            <option key={o.value} value={o.value}>
              {o.label}
            </option>
          ))}
        </Select>
      )}
      {next ? (
        <p className="page__hint">It stays shared with {new Intl.ListFormat('en').format(next.groups)}. New igloos get this version; those made before keep the one they have.</p>
      ) : (
        <>
          <TextField
            label="Name"
            value={name}
            onChange={(e) => setName(e.target.value)}
            error={at('name')}
            help={`${choices.naming_rule ? `Your firm names team templates ${choices.naming_rule.template}. ` : ''}Lower-case letters, numbers and dashes, 3 to 40 characters.`}
            autoComplete="off"
            spellCheck={false}
            maxLength={40}
            required
            data-tour="save-template-name"
          />
          <Select
            label="Group it belongs to"
            help={owner && `The owners of ${owner} look after it, and its storage is billed to ${owner}.`}
            value={group}
            onChange={(e) => setGroup(e.target.value)}
            required
            data-tour="save-template-group"
          >
            {choices.groups.length !== 1 && <option value="">Choose a group</option>}
            {choices.groups.map((g) => (
              <option key={g.id} value={g.id}>
                {g.name}
              </option>
            ))}
          </Select>
          {rest.length > 0 && (
            <fieldset className="new-igloo__group">
              <legend>Share with your other groups too</legend>
              {rest.map((g) => (
                <Checkbox key={g.id} label={g.name} checked={others.includes(g.id)} onChange={(e) => setOthers(e.target.checked ? [...others, g.id] : others.filter((o) => o !== g.id))} />
              ))}
            </fieldset>
          )}
          <Problem text={at('groups')} />
        </>
      )}
      <TextField
        label="Description (optional)"
        help={next ? 'Leave it empty to keep the one it has.' : undefined}
        value={description}
        maxLength={500}
        onChange={(e) => setDescription(e.target.value)}
      />
      <TextArea label={next ? 'What is new (optional)' : 'What is in it (optional)'} rows={2} value={note} maxLength={500} onChange={(e) => setNote(e.target.value)} />
      <Checkbox
        label="Keep the work folder"
        checked={keepWork}
        disabled={!choices.may_keep_work}
        onChange={(e) => setKeepWork(e.target.checked)}
        note={
          choices.may_keep_work
            ? 'Otherwise it is removed, with every clone. Clones that stay lose their links and settings, but carry their whole history.'
            : 'Firm data is attached to this igloo, so its work folder is removed.'
        }
        data-tour="save-template-work"
      />
      <details className="templates__details">
        <summary>What Iglu removes from the copy</summary>
        <p className="settings__help">
          Shell and program history, SSH keys, git and other sign-ins, dotfiles, editor settings, personal secrets, scheduled work, caches, logs and the igloo’s own keys.
          {igloo.workspace_kind === 'vm_windows' &&
            ' In Windows, also everything in Documents, Downloads and the other folders for your own files, what is on the desktop, and the settings of your programs. The programs stay.'}
        </p>
      </details>
      <p className="notice" data-tour="save-template-secrets">
        Iglu doesn’t look for passwords and keys in your other files. Remove them first: everyone who uses the template can read what stays.
      </p>
      <p className="page__hint">
        {choices.mode === 'auto'
          ? 'It is published by itself once it is scanned. If the scan finds something critical with a fix, an owner of each group decides.'
          : 'An owner of each group approves it before anyone can use it. They see what was removed, which packages changed and what the scan found.'}
      </p>
      {full && (
        <p className="notice notice--error" role="alert">
          You have as many team templates as you may: {choices.max}. {choices.templates.length > 0 ? 'Save this as the next version of one, or ask' : 'Ask'} an owner of its group to delete one.
        </p>
      )}
      <Problem text={at('other')} />
      <div className="page__actions">
        <Button type="button" onClick={onCancel}>
          Cancel
        </Button>
        <Button variant="primary" type="submit" loading={sending} disabled={full || (!next && (!name.trim() || !group))} data-tour="save-template-save">
          Save as team template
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
