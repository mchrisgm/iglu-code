import { useEffect, useState } from 'react'
import { ApiError, getJSON, sendJSON, type AdminUser } from '../api/client'
import { Button, Dialog, StatusBadge, TextField } from '../components'
import { requestState, type CommandExportRequest } from './commandAuditView'
import { useLoad } from './useLoad'

/** Whether an officer's export of a person may hold the commands they typed, and the way to ask (spec §21.1). `exports` counts the exports made here. */
export function CommandRequest({ person, exports }: { person: AdminUser; exports: number }) {
  const path = `/api/admin/users/${person.id}/command-request`
  const loaded = useLoad(() => getJSON<{ request?: CommandExportRequest }>(path))
  const [asking, setAsking] = useState(false)
  const { refresh } = loaded
  useEffect(() => {
    if (exports) refresh() // the export spent the agreement
  }, [exports, refresh])
  if (loaded.status === 'loading') return null
  if (loaded.status === 'error')
    return (
      <p className="notice notice--error" role="alert">
        Unable to check whether the export may hold typed commands. <Button onClick={loaded.retry}>Try again</Button>
      </p>
    )
  const r = loaded.data.request
  const state = r && requestState(r)
  const open = r?.status === 'waiting' || r?.status === 'approved'
  return (
    <div className="command-audit__ask" data-tour="privacy-commands">
      <p>
        {r?.status === 'approved'
          ? 'Your next export holds the commands they typed in their igloos and the recordings of their Windows desktops.'
          : 'Exports leave out the commands they typed in their igloos and the recordings of their Windows desktops, unless a command auditor agrees.'}
      </p>
      {state && (
        <p className="rows__meta">
          <StatusBadge tone={state.tone}>{state.word}</StatusBadge>
          <span className="rows__wrap">
            {state.text}
            {r.comment && `: “${r.comment}”`}
          </span>
        </p>
      )}
      {!open && (
        <Button onClick={() => setAsking(true)} data-tour="privacy-ask-commands">
          Ask for commands…
        </Button>
      )}
      {asking && (
        <Ask
          name={person.name}
          path={path}
          onClose={() => setAsking(false)}
          onDone={() => {
            setAsking(false)
            loaded.refresh()
          }}
        />
      )}
    </div>
  )
}

function Ask({ name, path, onClose, onDone }: { name: string; path: string; onClose: () => void; onDone: () => void }) {
  const [reason, setReason] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string>()
  const send = () => {
    setBusy(true)
    setError(undefined)
    sendJSON('POST', path, { reason: reason.trim() }).then(onDone, (e: unknown) => {
      setBusy(false)
      setError((e instanceof ApiError && e.detail) || 'Unable to send the request. Check your connection and try again.')
    })
  }
  return (
    <Dialog
      open
      onClose={onClose}
      title={`Ask for the commands of ${name}`}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" loading={busy} disabled={[...reason.trim()].length < 10} onClick={send} data-tour="privacy-ask-commands-send">
            Send request
          </Button>
        </>
      }
    >
      <p>The command auditors see your request and one of them answers. A yes covers your next export of {name}, within 7 days, with the recordings of their Windows desktops.</p>
      <TextField label="Reason" help="Why the export needs them. 10 to 500 characters." value={reason} maxLength={500} autoComplete="off" onChange={(e) => setReason(e.target.value)} />
      {error && (
        <p className="notice notice--error" role="alert">
          {error}
        </p>
      )}
    </Dialog>
  )
}
