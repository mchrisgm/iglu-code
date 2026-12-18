import { useEffect, useRef, useState } from 'react'
import { ApiError, deleteJSON, getJSON, sendJSON } from '../api/client'
import type { components } from '../api/schema'
import { Button, Dialog, ErrorState, Icon, Skeleton } from '../components'
import { deletable, savePointKind, savePointRows, unsavedText, type Igloo } from './iglooView'

type UnsavedRepo = components['schemas']['UnsavedRepo']
type SavePoint = components['schemas']['SavePoint']

const when = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' }).format

/** What the person is about to do to one save point, once they have picked it. */
type Pending = { point: SavePoint; verb: 'restore' | 'delete'; discards?: string[] }

/**
 * An igloo's save points, newest first, to restore (resume, for a saved
 * igloo), reset to base, or delete (spec §12.6, §12.8). Restoring and
 * deleting are confirmed first, naming what is lost.
 */
export function SavePoints({ igloo, onClose, onChanged }: { igloo: Igloo; onClose: () => void; onChanged: (i: Igloo) => void }) {
  const [points, setPoints] = useState<SavePoint[]>()
  const [failed, setFailed] = useState(false)
  const [pending, setPending] = useState<Pending>()
  const [unsaved] = useUnsaved(igloo)
  const [sending, setSending] = useState(false)
  const [problem, setProblem] = useState('')
  const key = useRef(crypto.randomUUID())
  const resuming = igloo.status === 'saved'

  const load = () => {
    setFailed(false)
    getJSON<{ save_points: SavePoint[] }>(`/api/igloos/${igloo.id}/save-points`).then(
      ({ save_points }) => setPoints(save_points),
      () => setFailed(true),
    )
  }
  useEffect(load, [igloo.id])

  const fail = (e: ApiError) => {
    setSending(false)
    setProblem(e.detail || 'Unable to do that. Check your connection and try again.')
  }
  const rollback = (point: SavePoint) => (point.kind === 'base' ? `/api/igloos/${igloo.id}/reset` : `/api/igloos/${igloo.id}/restore`)

  // Ask the server what a restore would delete, then show it before anything happens.
  const pickRestore = (point: SavePoint) => {
    setProblem('')
    sendJSON<Igloo>('POST', rollback(point), { name: point.name }).then(onChanged, (e: ApiError) => {
      if (e.code === 'confirmation_required') {
        const discards = Array.isArray(e.details.discards) ? (e.details.discards as string[]) : []
        setPending({ point, verb: 'restore', discards })
      } else fail(e)
    })
  }

  const confirm = () => {
    if (!pending) return
    setSending(true)
    setProblem('')
    const done =
      pending.verb === 'delete'
        ? deleteJSON<Igloo>(`/api/igloos/${igloo.id}/save-points/${encodeURIComponent(pending.point.name)}`)
        : sendJSON<Igloo>('POST', rollback(pending.point), { name: pending.point.name, confirm: true }, { 'Idempotency-Key': key.current })
    done.then(onChanged, (e: ApiError) => {
      key.current = crypto.randomUUID()
      fail(e)
    })
  }

  const go = pending && (pending.verb === 'delete' ? 'Delete save point' : resuming ? 'Resume from here' : 'Restore')
  return (
    <Dialog
      open
      onClose={onClose}
      title={pending ? (pending.verb === 'delete' ? 'Delete this save point?' : resuming ? 'Resume from this save point?' : 'Restore this save point?') : `Save points of ${igloo.name}`}
      footer={
        pending ? (
          <>
            <Button onClick={() => setPending(undefined)}>Back</Button>
            <Button variant="danger" loading={sending} onClick={confirm} data-tour="save-point-confirm">
              {go}
            </Button>
          </>
        ) : (
          <Button onClick={onClose}>Close</Button>
        )
      }
    >
      {pending ? (
        <>
          <p className="rows__meta">
            {pending.point.note || savePointKind(pending.point.kind)} · {pending.point.name}
          </p>
          {pending.verb === 'delete' ? (
            <p>The save point is deleted and cannot be brought back.</p>
          ) : (
            <>
              <p>
                Every change since {pending.point.taken_at ? when(new Date(pending.point.taken_at)) : 'this save point'} is lost
                {resuming ? ', then the igloo starts with your current settings.' : '.'}
              </p>
              {pending.discards && pending.discards.length > 0 && (
                <p>
                  These later save points are deleted too: <span className="finish__files">{pending.discards.join(', ')}</span>
                </p>
              )}
              <Unsaved repos={unsaved} advice="Restoring loses it. Push it first if you want to keep it." />
            </>
          )}
        </>
      ) : (
        <>
          <p className="notice">
            A save point keeps files and installed tools, not running programs. One taken while the igloo runs holds the files as they were at that moment, like
            after a power cut.
          </p>
          {!points ? (
            failed ? (
              <ErrorState title="Can’t load the save points" onRetry={load}>
                Check your connection and try again.
              </ErrorState>
            ) : (
              <Skeleton label="Loading save points" />
            )
          ) : (
            <ul className="rows" aria-label="Save points" data-tour="save-point-list">
              {savePointRows(points).map((p) => (
                <li key={p.name} className="rows__split">
                  <div>
                    <span className="rows__title">{p.note || (p.taken_at ? when(new Date(p.taken_at)) : savePointKind(p.kind))}</span>
                    <span className="rows__meta">
                      <span>{savePointKind(p.kind)}</span>
                      {p.taken_at && <span>{when(new Date(p.taken_at))}</span>}
                      <span>{p.name}</span>
                    </span>
                  </div>
                  <div className="save-point__actions">
                    {(p.kind === 'base' || deletable(p.kind)) && (
                      <Button onClick={() => pickRestore(p)} aria-label={`${resuming ? 'Resume from' : p.kind === 'base' ? 'Reset to' : 'Restore'} ${p.name}`}>
                        {resuming ? 'Resume from here' : p.kind === 'base' ? 'Reset' : 'Restore'}
                      </Button>
                    )}
                    {deletable(p.kind) && (
                      <Button variant="ghost" onClick={() => setPending({ point: p, verb: 'delete' })} aria-label={`Delete ${p.name}`}>
                        Delete
                      </Button>
                    )}
                  </div>
                </li>
              ))}
            </ul>
          )}
        </>
      )}
      {problem && (
        <p className="notice notice--error" role="alert">
          {problem}
        </p>
      )}
    </Dialog>
  )
}

/** The repositories of a running igloo holding work on no remote, once asked (spec §12.8). */
export function useUnsaved(igloo: Igloo) {
  const [repos, setRepos] = useState<UnsavedRepo[] | undefined>(igloo.status === 'running' ? undefined : [])
  useEffect(() => {
    if (igloo.status !== 'running') return
    getJSON<{ repos: UnsavedRepo[] }>(`/api/igloos/${igloo.id}/unsaved-work`).then(
      (w) => setRepos(w.repos),
      () => setRepos([]), // Finish asks the agent again when it saves
    )
  }, [igloo.id, igloo.status])
  return [repos, setRepos] as const
}

/** Warns about work on no remote, listing the repositories and their changed files. */
export function Unsaved({ repos, advice }: { repos?: UnsavedRepo[]; advice: string }) {
  if (!repos) return <Skeleton label="Checking for work that is not pushed" />
  if (repos.length === 0) return null
  return (
    <div className="callout" role="alert" data-tour="igloo-unsaved-work">
      <Icon name="alert" />
      <div>
        <p>Some work is not pushed to a remote:</p>
        <ul className="finish__repos">
          {repos.map((r) => (
            <li key={r.dir}>
              {unsavedText(r)}
              {r.files.length > 0 && (
                <span className="finish__files">
                  {r.files.join(', ')}
                  {r.changed > r.files.length && ' …'}
                </span>
              )}
            </li>
          ))}
        </ul>
        <p>{advice}</p>
      </div>
    </div>
  )
}
