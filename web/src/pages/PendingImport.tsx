import { useId, useState } from 'react'
import { ApiError, sendJSON, type PendingImportRow } from '../api/client'
import { Button, Dialog, StatusBadge, TextField } from '../components'
import { importBadge } from './pendingView'
import { StepUp } from './StepUp'

const example = 'email,groups,roles,persona,active_from,expires_at,github_login,note\njane.doe@firm.example,Analysts,,analyst,2027-01-06,,,Welcome to the graduate programme'

/** Inviting people from a CSV file: check every row first, then invite them all (spec §4.2). */
export function ImportInvitations({ onClose, onInvited }: { onClose: () => void; onInvited: (text: string) => void }) {
  const [text, setText] = useState('')
  const [rows, setRows] = useState<PendingImportRow[]>()
  // Set once applied: the rows stay on screen until the person closes them.
  const [done, setDone] = useState<string>()
  const [busy, setBusy] = useState(false)
  const [failed, setFailed] = useState<string>()
  const [askSignIn, setAskSignIn] = useState(false)
  const textId = useId()
  const good = rows?.filter((r) => r.status === 'ok').length ?? 0

  const changed = (next: string) => {
    setText(next)
    setRows(undefined)
    setFailed(undefined)
  }
  const send = (apply: boolean) => {
    setBusy(true)
    setFailed(undefined)
    sendJSON<{ rows: PendingImportRow[]; invited: number }>('POST', '/api/admin/pending-users/import', { csv: text, apply }).then(
      (answer) => {
        setBusy(false)
        setRows(answer.rows)
        if (apply) setDone(answer.invited === 1 ? 'Invited 1 person.' : `Invited ${answer.invited} people.`)
      },
      (error: unknown) => {
        setBusy(false)
        const e = error instanceof ApiError ? error : new ApiError(0)
        if (e.code === 'step_up_required') setAskSignIn(true)
        else if (e.code === 'change_proposed') onInvited('Sent for approval: the file gives roles, so a second person approves it first.')
        else setFailed(e.detail || 'Unable to reach Iglu. Check your connection and try again.')
      },
    )
  }

  if (askSignIn) return <StepUp open onClose={onClose} />
  return (
    <Dialog
      open
      onClose={done ? () => onInvited(done) : onClose}
      title="Import invitations"
      footer={
        done ? (
          <Button variant="primary" onClick={() => onInvited(done)}>
            Done
          </Button>
        ) : (
          <>
            <Button onClick={onClose}>Cancel</Button>
            {rows ? (
              <Button variant="primary" loading={busy} disabled={good !== rows.length} onClick={() => send(true)} data-tour="pending-import-apply">
                {rows.length === 1 ? 'Invite 1 person' : `Invite ${rows.length} people`}
              </Button>
            ) : (
              <Button variant="primary" loading={busy} disabled={text.trim() === ''} onClick={() => send(false)} data-tour="pending-import-check">
                Check
              </Button>
            )}
          </>
        )
      }
    >
      <div className="field">
        <label className="field__label" htmlFor={textId}>
          CSV
        </label>
        <textarea
          id={textId}
          className="field__input field__input--area field__input--pem"
          rows={6}
          value={text}
          onChange={(e) => changed(e.target.value)}
          readOnly={!!done}
          aria-describedby={`${textId}-note`}
          placeholder={example}
          spellCheck={false}
          maxLength={1_000_000}
          data-tour="pending-import-text"
        />
        <p id={`${textId}-note`} className="field__help">
          A header row, then one person per row. Only email is required. Name groups and roles separated by semicolons; roles hold for the whole organisation. The person reads note on their first day; only admins see admin_note. At most 500 people.
        </p>
      </div>
      <TextField
        label="Or read a CSV file"
        disabled={!!done}
        type="file"
        accept=".csv,text/csv"
        onChange={(e) => {
          const file = e.target.files?.[0]
          if (file) void file.text().then(changed)
        }}
      />
      {rows && (
        <section aria-label="Preview" data-tour="pending-import-preview">
          <p role="status">{done ?? (good === rows.length ? `All ${rows.length} can be invited.` : `${rows.length - good} of ${rows.length} rows need fixing. Nobody is invited until every row passes.`)}</p>
          <ul className="rows" aria-label="Rows">
            {rows.map((row) => {
              const badge = importBadge(row)
              return (
                <li key={row.line}>
                  <div className="rows__title">
                    <span className="rows__wrap">
                      Line {row.line}: {row.email || 'no email'}
                    </span>
                    <StatusBadge tone={badge.tone}>{badge.text}</StatusBadge>
                  </div>
                  <div className="rows__meta">
                    {row.message && <span>{row.message}</span>}
                    {row.groups.length > 0 && <span>{row.groups.join(', ')}</span>}
                    {row.roles.length > 0 && <span>Roles: {row.roles.join(', ')}</span>}
                  </div>
                </li>
              )
            })}
          </ul>
        </section>
      )}
      {failed && (
        <p className="notice notice--error" role="alert">
          {failed}
        </p>
      )}
    </Dialog>
  )
}
