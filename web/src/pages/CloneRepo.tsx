import { useRef, useState } from 'react'
import { ApiError, sendJSON } from '../api/client'
import { Button, Dialog } from '../components'
import type { Igloo } from './iglooView'
import { Repositories, useRepos, type Row } from './NewIgloo'

const none: Row = { id: 0, provider: 'github', repo: '' }

/** "Clone a repository" into a running igloo, with the setup dialog's repository row (spec §10). */
export function CloneRepo({ igloo }: { igloo: Igloo }) {
  const [open, setOpen] = useState(false)
  const [started, setStarted] = useState('')
  return (
    <>
      <Button variant="ghost" onClick={() => setOpen(true)} data-tour="igloo-clone">
        Clone a repository
      </Button>
      {started && <p role="status">{`Cloning ${started}. Its card on the Dashboard shows how it is going.`}</p>}
      {open && (
        <CloneDialog
          igloo={igloo}
          onClose={() => setOpen(false)}
          onStarted={(repo) => {
            setStarted(repo)
            setOpen(false)
          }}
        />
      )}
    </>
  )
}

function CloneDialog({ igloo, onClose, onStarted }: { igloo: Igloo; onClose: () => void; onStarted: (repo: string) => void }) {
  const repos = useRepos()
  const [rows, setRows] = useState<Row[]>([none])
  const [sending, setSending] = useState(false)
  const [problem, setProblem] = useState('')
  const key = useRef(crypto.randomUUID())
  const { id: _, ...clone } = rows[0] ?? none
  const send = () => {
    setSending(true)
    setProblem('')
    sendJSON<Igloo>('POST', `/api/igloos/${igloo.id}/clone`, clone, { 'Idempotency-Key': key.current }).then(
      () => onStarted(clone.repo),
      (e: unknown) => {
        setSending(false)
        key.current = crypto.randomUUID()
        setProblem((e instanceof ApiError && e.status && e.detail) || 'Unable to clone. Check your connection and try again.')
      },
    )
  }
  return (
    <Dialog
      open
      onClose={onClose}
      title={`Clone into ${igloo.name}`}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" loading={sending} disabled={!clone.repo} onClick={send}>
            Clone
          </Button>
        </>
      }
    >
      <Repositories repos={repos.list} refresh={repos.refresh} refreshing={repos.refreshing} rows={rows} onRows={setRows} max={1} />
      {problem && (
        <p className="notice notice--error" role="alert">
          {problem}
        </p>
      )}
    </Dialog>
  )
}
