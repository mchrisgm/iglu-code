import { useId, useState } from 'react'
import { ApiError, sendJSON, type GroupDetail, type GroupImport, type GroupImportRow, type GroupMember, type PendingMember } from '../api/client'
import { Button, Dialog, Select, TextField } from '../components'
import { endOfDay } from './assignmentView'
import { importAdds, importOutcome, memberSources, reasonOK } from './groupView'
import { personaText } from './pendingView'
import { StepUp } from './StepUp'

// shortcut: after signing in again the person types the list again; keep the
// draft across the step-up (as Give role does) if people find that a chore.

/** Adding people from a pasted list or a CSV file: preview first, then add (spec §5.1). */
export function AddPeople({ group, canOverride, onClose, onAdded }: { group: GroupDetail; canOverride: boolean; onClose: () => void; onAdded: (added: number, invited: number) => void }) {
  const [text, setText] = useState('')
  const [format, setFormat] = useState<'list' | 'csv'>('list')
  const [ends, setEnds] = useState('')
  const [preview, setPreview] = useState<GroupImportRow[]>()
  const [asked, setAsked] = useState(false)
  const [busy, setBusy] = useState(false)
  const [failed, setFailed] = useState<string>()
  // Adding was refused by an information barrier (spec §5.9).
  const [blocked, setBlocked] = useState(false)
  const [reason, setReason] = useState('')
  const [askSignIn, setAskSignIn] = useState(false)
  const textId = useId()
  const empty = text.trim() === ''

  const changed = (next: { text?: string; format?: 'list' | 'csv'; ends?: string }) => {
    if (next.text !== undefined) setText(next.text)
    if (next.format !== undefined) setFormat(next.format)
    if (next.ends !== undefined) setEnds(next.ends)
    setPreview(undefined)
    setFailed(undefined)
    setBlocked(false)
  }

  const send = (apply: boolean) => {
    setAsked(true)
    if (empty) return
    setBusy(true)
    setFailed(undefined)
    const override = apply && blocked && canOverride ? reason.trim() : undefined
    sendJSON<GroupImport>('POST', `/api/admin/groups/${group.id}/members/import`, { format, text, expires_at: endOfDay(ends), apply, barrier_override_reason: override }).then(
      (answer) => {
        setBusy(false)
        if (apply) onAdded(answer.added, answer.invited)
        else setPreview(answer.rows)
      },
      (error: unknown) => {
        setBusy(false)
        const { code, detail } = error instanceof ApiError ? error : new ApiError(0)
        if (code === 'step_up_required') setAskSignIn(true)
        else {
          if (code === 'barrier_conflict') setBlocked(true)
          setFailed(detail || 'Unable to reach Iglu. Check your connection and try again.')
        }
      },
    )
  }

  if (askSignIn) return <StepUp open onClose={onClose} />
  const overriding = blocked && canOverride
  const adds = preview ? importAdds(preview) : 0
  return (
    <Dialog
      open
      onClose={onClose}
      title={`Add people to ${group.name}`}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          {preview ? (
            <Button variant="primary" loading={busy} disabled={adds === 0 || (overriding && !reasonOK(reason))} onClick={() => send(true)}>
              {overriding ? 'Override and add' : adds === 1 ? 'Add 1 person' : `Add ${adds} people`}
            </Button>
          ) : (
            <Button variant="primary" loading={busy} onClick={() => send(false)}>
              Preview
            </Button>
          )}
        </>
      }
    >
      <div className="field">
        <label className="field__label" htmlFor={textId}>
          People
        </label>
        <textarea
          id={textId}
          className="field__input field__input--area field__input--pem"
          rows={6}
          value={text}
          onChange={(e) => changed({ text: e.target.value, format: format === 'csv' && e.target.value !== '' ? 'csv' : 'list' })}
          aria-invalid={asked && empty ? true : undefined}
          aria-describedby={`${textId}-note`}
          placeholder={'alice@firm.example\nbob-brown'}
          spellCheck={false}
          maxLength={100_000}
          data-tour="group-add-people"
        />
        {asked && empty ? (
          <p id={`${textId}-note`} className="field__error">
            Enter at least one sign-in name, email address or GitHub login.
          </p>
        ) : (
          <p id={`${textId}-note`} className="field__help">
            Sign-in names, email addresses or GitHub logins, one per line or separated by commas. An email address nobody has signed in with is invited, and joins at their first sign-in.
          </p>
        )}
      </div>
      <TextField
        label="Or read a CSV file"
        type="file"
        accept=".csv,text/csv"
        help="The first column of each row is read, and a header row is skipped."
        onChange={(e) => {
          const file = e.target.files?.[0]
          if (file) void file.text().then((content) => changed({ text: content, format: 'csv' }))
        }}
      />
      <TextField
        label="Membership ends"
        type="date"
        help="Optional. Memberships stop at the end of this day. Leave it empty for no end date."
        value={ends}
        onChange={(e) => changed({ ends: e.target.value })}
      />
      {preview && (
        <section aria-label="Preview" data-tour="group-import-preview">
          <p role="status">{adds === 0 ? 'Nobody in this list can be added.' : `${adds} of ${preview.length} entries can be added. The rest are skipped.`}</p>
          <ul className="rows" aria-label="Entries">
            {preview.map((row, i) => (
              <li key={`${i}-${row.input}`}>
                <span>{row.input}</span>
                <div className="rows__meta">
                  <span>{importOutcome(row)}</span>
                </div>
              </li>
            ))}
          </ul>
        </section>
      )}
      {failed && (
        <p className="notice notice--error" role="alert">
          {failed}
        </p>
      )}
      {overriding && (
        <TextField
          label="Reason for overriding the barrier"
          help="10 to 500 characters. It is audited, and these people can then share with neither side."
          value={reason}
          maxLength={500}
          onChange={(e) => setReason(e.target.value)}
          data-tour="group-barrier-reason"
        />
      )}
    </Dialog>
  )
}

/** Taking away a membership added by hand is confirmed: it takes effect at once. */
export function RemoveMember({ group, member, onClose, onRemoved }: { group: GroupDetail; member: GroupMember; onClose: () => void; onRemoved: () => void }) {
  const [busy, setBusy] = useState(false)
  const [failed, setFailed] = useState<string>()
  const [askSignIn, setAskSignIn] = useState(false)
  const stays = memberSources({ ...member, direct: false }, new Date())

  const remove = () => {
    setBusy(true)
    setFailed(undefined)
    sendJSON<void>('DELETE', `/api/admin/groups/${group.id}/members/${member.user.id}`).then(onRemoved, (error: unknown) => {
      setBusy(false)
      const { code, detail } = error instanceof ApiError ? error : new ApiError(0)
      if (code === 'step_up_required') setAskSignIn(true)
      else setFailed(detail || 'Unable to remove the member. Check your connection and try again.')
    })
  }

  if (askSignIn) return <StepUp open onClose={onClose} />
  return (
    <Dialog
      open
      onClose={onClose}
      title={`Remove ${member.user.name} from ${group.name}?`}
      footer={
        <>
          <Button onClick={onClose}>Keep them</Button>
          <Button variant="danger" loading={busy} onClick={remove}>
            Remove member
          </Button>
        </>
      }
    >
      <p>
        {stays.length === 0
          ? 'They stop being a member at once, along with anything the group gives them. You can add them again later.'
          : `Their membership added by hand ends at once. They stay a member in other ways: ${stays.join('; ')}.`}
      </p>
      {failed && (
        <p className="notice notice--error" role="alert">
          {failed}
        </p>
      )}
    </Dialog>
  )
}

/** Taking someone who has not signed in yet out of the group (spec §4.2). */
export function RemovePending({ group, person, onClose, onRemoved }: { group: GroupDetail; person: PendingMember; onClose: () => void; onRemoved: () => void }) {
  const [busy, setBusy] = useState(false)
  const [failed, setFailed] = useState<string>()
  const [askSignIn, setAskSignIn] = useState(false)

  const remove = () => {
    setBusy(true)
    setFailed(undefined)
    sendJSON<void>('DELETE', `/api/groups/${group.id}/pending-members/${person.id}`).then(onRemoved, (error: unknown) => {
      setBusy(false)
      const { code, detail } = error instanceof ApiError ? error : new ApiError(0)
      if (code === 'step_up_required') setAskSignIn(true)
      else setFailed(detail || 'Unable to remove them. Check your connection and try again.')
    })
  }

  if (askSignIn) return <StepUp open onClose={onClose} />
  return (
    <Dialog
      open
      onClose={onClose}
      title={`Remove ${person.display_name || person.email} from ${group.name}?`}
      footer={
        <>
          <Button onClick={onClose}>Keep them</Button>
          <Button variant="danger" loading={busy} onClick={remove}>
            Remove member
          </Button>
        </>
      }
    >
      <p>They will not join this group when they first sign in. If their invitation then gives nothing else, it is revoked.</p>
      {failed && (
        <p className="notice notice--error" role="alert">
          {failed}
        </p>
      )}
    </Dialog>
  )
}

/** Inviting someone into the group by email before their first sign-in (spec §4.2). */
export function InviteByEmail({ group, onClose, onInvited }: { group: GroupDetail; onClose: () => void; onInvited: (email: string) => void }) {
  const [email, setEmail] = useState('')
  const [starts, setStarts] = useState('')
  const [ends, setEnds] = useState('')
  const [persona, setPersona] = useState('')
  const [welcome, setWelcome] = useState('')
  const [login, setLogin] = useState('')
  const [busy, setBusy] = useState(false)
  const [failed, setFailed] = useState<{ field: string; detail: string }>()
  const [askSignIn, setAskSignIn] = useState(false)

  const send = () => {
    setBusy(true)
    setFailed(undefined)
    sendJSON<unknown>('POST', `/api/groups/${group.id}/pending-members`, {
      email: email.trim(),
      active_from: starts || undefined,
      expires_at: endOfDay(ends),
      persona: persona || undefined,
      welcome_note: welcome || undefined,
      github_login: login.trim() || undefined,
    }).then(
      () => onInvited(email.trim()),
      (error: unknown) => {
        setBusy(false)
        const e = error instanceof ApiError ? error : new ApiError(0)
        if (e.code === 'step_up_required') setAskSignIn(true)
        else if (e.code === 'change_proposed') onInvited(email.trim())
        else setFailed({ field: typeof e.details.field === 'string' ? e.details.field : '', detail: e.detail || 'Unable to reach Iglu. Check your connection and try again.' })
      },
    )
  }

  if (askSignIn) return <StepUp open onClose={onClose} />
  const on = (field: string) => (failed && (failed.field === field || (field === 'email' && !['active_from', 'expires_at', 'persona', 'welcome_note', 'github_login'].includes(failed.field))) ? failed.detail : undefined)
  return (
    <Dialog
      open
      onClose={onClose}
      title={`Invite someone to ${group.name}`}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" loading={busy} disabled={email.trim() === ''} onClick={send} data-tour="group-invite-send">
            Invite
          </Button>
        </>
      }
    >
      <p className="page__hint">
        For someone who has not signed in to Iglu yet. They join the group at their first sign-in. If they are already invited, the group is added and the rest of their invitation stays as it is.
      </p>
      <TextField label="Email" type="email" value={email} maxLength={254} autoComplete="off" onChange={(e) => setEmail(e.target.value)} error={on('email')} required />
      <TextField label="Access starts on" type="date" value={starts} help="Optional." onChange={(e) => setStarts(e.target.value)} error={on('active_from')} />
      <TextField label="Membership ends on" type="date" value={ends} help="Optional." onChange={(e) => setEnds(e.target.value)} error={on('expires_at')} />
      <Select label="What they will mostly do" value={persona} help="Skips that question on their first sign-in." onChange={(e) => setPersona(e.target.value)} error={on('persona')}>
        <option value="">Let them choose</option>
        <option value="developer">{personaText.developer}</option>
        <option value="analyst">{personaText.analyst}</option>
        <option value="other">{personaText.other}</option>
      </Select>
      <TextField label="Welcome note" value={welcome} maxLength={1000} help="Optional. Shown to them on their first day." onChange={(e) => setWelcome(e.target.value)} error={on('welcome_note')} />
      <TextField label="GitHub login" value={login} maxLength={39} spellCheck={false} help="Only for people who sign in with GitHub, such as contractors." onChange={(e) => setLogin(e.target.value)} error={on('github_login')} />
    </Dialog>
  )
}
