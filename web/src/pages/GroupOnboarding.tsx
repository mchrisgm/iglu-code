import { useState } from 'react'
import { useOutletContext } from 'react-router'
import { ApiError, sendJSON, type GroupDetail, type Me } from '../api/client'
import { Button, Checkbox, Dialog, Select, TextField } from '../components'
import { personaText, tutorialsOf } from './pendingView'
import { StepUp } from './StepUp'

type Onboarding = GroupDetail['onboarding']

/** A group's first-day settings (spec §4.2): who its members are taken to be, what greets them, and what they learn first. */
export function GroupOnboarding({ group, onChanged }: { group: GroupDetail; onChanged: () => void }) {
  const me = useOutletContext<Me>()
  const [editing, setEditing] = useState(false)
  const o = group.onboarding
  if (group.builtin) return null
  return (
    <section aria-labelledby="onboarding-heading" data-tour="group-onboarding">
      <div className="page__section-header">
        <h2 id="onboarding-heading">First day</h2>
        {me.permissions.includes('groups.manage') && (
          <Button onClick={() => setEditing(true)} data-tour="group-onboarding-edit">
            Edit first day
          </Button>
        )}
      </div>
      <dl className="facts">
        <dt>Persona</dt>
        <dd>{o.default_persona ? personaText[o.default_persona] : 'Asked on their first day'}</dd>
        <dt>Welcome message</dt>
        <dd>{o.welcome_message || 'None'}</dd>
        <dt>Pinned tutorials</dt>
        <dd className="rows__wrap">{o.tutorials.length === 0 ? 'None' : o.tutorials.join(', ')}</dd>
        <dt>Guided tour</dt>
        <dd>{o.tour_mandatory ? 'Required' : 'Optional'}</dd>
      </dl>
      {editing && (
        <EditOnboarding
          group={group}
          onClose={() => setEditing(false)}
          onSaved={() => {
            setEditing(false)
            onChanged()
          }}
        />
      )}
    </section>
  )
}

function EditOnboarding({ group, onClose, onSaved }: { group: GroupDetail; onClose: () => void; onSaved: () => void }) {
  const [draft, setDraft] = useState<Onboarding>(group.onboarding)
  const [tutorials, setTutorials] = useState(group.onboarding.tutorials.join(', '))
  const [busy, setBusy] = useState(false)
  const [failed, setFailed] = useState<string>()
  const [askSignIn, setAskSignIn] = useState(false)
  const save = () => {
    setBusy(true)
    setFailed(undefined)
    sendJSON('PATCH', `/api/admin/groups/${group.id}`, { version: group.version, onboarding: { ...draft, tutorials: tutorialsOf(tutorials) } }).then(onSaved, (error: unknown) => {
      setBusy(false)
      const e = error instanceof ApiError ? error : new ApiError(0)
      if (e.code === 'step_up_required') setAskSignIn(true)
      else setFailed(e.detail || 'Unable to reach Iglu. Check your connection and try again.')
    })
  }
  if (askSignIn) return <StepUp open onClose={onClose} />
  return (
    <Dialog
      open
      onClose={onClose}
      title={`First day in ${group.name}`}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" loading={busy} onClick={save} data-tour="group-onboarding-save">
            Save
          </Button>
        </>
      }
    >
      {failed && (
        <p className="field__error" role="alert">
          {failed}
        </p>
      )}
      <Select
        label="Persona"
        value={draft.default_persona}
        help="Used when an invitation sets none, so the welcome flow does not ask."
        onChange={(e) => setDraft({ ...draft, default_persona: e.target.value as Onboarding['default_persona'] })}
      >
        <option value="">Ask them</option>
        <option value="developer">{personaText.developer}</option>
        <option value="analyst">{personaText.analyst}</option>
        <option value="other">{personaText.other}</option>
      </Select>
      <TextField
        label="Welcome message"
        value={draft.welcome_message}
        maxLength={1000}
        help="Shown on members' welcome screen, beside their personal note."
        onChange={(e) => setDraft({ ...draft, welcome_message: e.target.value })}
      />
      <TextField label="Pinned tutorials" value={tutorials} help="Tutorial ids, separated by commas, in the order to take them." onChange={(e) => setTutorials(e.target.value)} />
      <Checkbox label="Members must take the guided tour" checked={draft.tour_mandatory} onChange={(e) => setDraft({ ...draft, tour_mandatory: e.target.checked })} />
    </Dialog>
  )
}
