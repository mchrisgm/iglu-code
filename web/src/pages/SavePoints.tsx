import { useEffect, useState } from 'react'
import { ApiError, deleteJSON, getJSON, sendJSON, sendOnce } from '../api/client'
import type { components } from '../api/schema'
import { Button, Dialog, ErrorState, Icon, Skeleton, TextField } from '../components'
import { backupScheduleText, verifyText, backupTitle, deletable, keepsPrograms, restoredName, savePointKind, savePointRows, unsavedText, type Igloo } from './iglooView'
import { dateFormat } from '../time'

type UnsavedRepo = components['schemas']['UnsavedRepo']
type SavePoint = components['schemas']['SavePoint']
type IglooBackup = components['schemas']['IglooBackup']
type Backups = { backups: IglooBackup[]; schedule: 'off' | 'daily' | 'weekly' }

const when = dateFormat({ dateStyle: 'medium', timeStyle: 'short' }).format

/** What the person is about to do to one save point, once they have picked it. */
type Pending = { point: SavePoint; verb: 'restore' | 'delete'; discards?: string[] }

/** What the person is about to do with one backup: restore it in place, or as a new igloo (spec §15.3). */
type BackupPending = { backup: IglooBackup; verb: 'restore'; discards: string[] } | { backup: IglooBackup; verb: 'new' }

/**
 * An igloo's save points, newest first, to restore (resume, for a saved
 * igloo), reset to base, or delete (spec §12.6, §12.8), and its backups
 * (§15.3). Restoring and deleting are confirmed first, naming what is lost.
 */
export function SavePoints({ igloo, reset, onClose, onChanged, onCreated }: { igloo: Igloo; /** Go straight to resetting to base, with its confirmation. */ reset?: boolean; onClose: () => void; onChanged: (i: Igloo) => void; onCreated: () => void }) {
  const [points, setPoints] = useState<SavePoint[]>()
  const [may, setMay] = useState({ restore: true, reset: true })
  const [backups, setBackups] = useState<Backups>()
  const [backing, setBacking] = useState<BackupPending>()
  const [newName, setNewName] = useState(restoredName(igloo.name))
  const [failed, setFailed] = useState(false)
  const [pending, setPending] = useState<Pending>()
  const [unsaved] = useUnsaved(igloo)
  const [sending, setSending] = useState(false)
  const [problem, setProblem] = useState('')
  const [send] = useState(sendOnce)
  const resuming = igloo.status === 'saved'
  // Of an igloo in error only a backup can be put back.
  const broken = igloo.status === 'error'

  const load = () => {
    setFailed(false)
    getJSON<{ save_points: SavePoint[]; may_restore: boolean; may_reset: boolean }>(`/api/igloos/${igloo.id}/save-points`).then(
      ({ save_points, may_restore, may_reset }) => {
        setMay({ restore: may_restore, reset: may_reset })
        setPoints(save_points)
      },
      () => setFailed(true),
    )
  }
  useEffect(() => {
    if (!broken) load()
  }, [igloo.id, broken])
  useEffect(() => {
    getJSON<Backups>(`/api/igloos/${igloo.id}/backups`).then(setBackups, () => setBackups({ backups: [], schedule: 'off' }))
  }, [igloo.id])

  // Ask the server what restoring in place would delete, then show it before anything happens.
  const pickBackup = (backup: IglooBackup) => {
    setProblem('')
    sendJSON<Igloo>('POST', `/api/igloos/${igloo.id}/backups/restore`, { volid: backup.volid }).then(onChanged, (e: ApiError) => {
      if (e.code === 'confirmation_required') {
        setBacking({ backup, verb: 'restore', discards: Array.isArray(e.details.discards) ? (e.details.discards as string[]) : [] })
      } else fail(e)
    })
  }
  const confirmBackup = () => {
    if (!backing) return
    setSending(true)
    setProblem('')
    if (backing.verb === 'restore') {
      send<Igloo>('POST', `/api/igloos/${igloo.id}/backups/restore`, { volid: backing.backup.volid, confirm: true }).then(onChanged, fail)
    } else {
      send<Igloo>('POST', `/api/igloos/${igloo.id}/backups/restore-as-new`, { volid: backing.backup.volid, name: newName.trim() }).then(onCreated, fail)
    }
  }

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

  const base = reset ? points?.find((p) => p.kind === 'base') : undefined
  useEffect(() => {
    if (base) pickRestore(base)
  }, [base?.name])

  const confirm = () => {
    if (!pending) return
    setSending(true)
    setProblem('')
    const done =
      pending.verb === 'delete'
        ? deleteJSON<Igloo>(`/api/igloos/${igloo.id}/save-points/${encodeURIComponent(pending.point.name)}`)
        : send<Igloo>('POST', rollback(pending.point), { name: pending.point.name, confirm: true })
    done.then(onChanged, fail)
  }

  const go = pending && (pending.verb === 'delete' ? 'Delete save point' : resuming ? 'Resume from here' : 'Restore')
  return (
    <Dialog
      open
      onClose={onClose}
      title={
        backing
          ? backing.verb === 'restore'
            ? 'Restore this backup?'
            : 'Restore as a new igloo?'
          : pending
            ? pending.verb === 'delete'
              ? 'Delete this save point?'
              : resuming
                ? 'Resume from this save point?'
                : 'Restore this save point?'
            : `${broken ? 'Backups' : 'Save points'} of ${igloo.name}`
      }
      footer={
        backing ? (
          <>
            <Button onClick={() => (setBacking(undefined), setProblem(''))}>Back</Button>
            {backing.verb === 'restore' ? (
              <Button variant="danger" loading={sending} onClick={confirmBackup} data-tour="backup-confirm">
                Restore backup
              </Button>
            ) : (
              <Button variant="primary" loading={sending} onClick={confirmBackup} disabled={!newName.trim()} data-tour="backup-new-confirm">
                Make the igloo
              </Button>
            )}
          </>
        ) : pending ? (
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
      {backing ? (
        <>
          <p className="rows__meta">{backupTitle(new Date(backing.backup.taken_at))}</p>
          {backing.verb === 'restore' ? (
            <>
              <p>The igloo’s disk is replaced with this backup, then the igloo starts. Every change since the backup is lost.</p>
              {backing.discards.length > 0 && (
                <p>
                  Every save point goes too: <span className="finish__files">{backing.discards.join(', ')}</span>
                </p>
              )}
              <Unsaved repos={unsaved} advice="Restoring loses it. Push it first if you want to keep it." />
            </>
          ) : (
            <>
              <p>A new igloo is made from this backup, with this igloo’s template and settings. This igloo stays as it is.</p>
              <TextField label="Name of the new igloo" value={newName} maxLength={64} onChange={(e) => setNewName(e.target.value)} />
            </>
          )}
        </>
      ) : pending ? (
        <>
          <p className="rows__meta">
            {pending.point.note || savePointKind(pending.point.kind)} · {pending.point.name}
            {pending.point.programs && ' · with the programs that were running'}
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
          {!broken && (
            <>
              <p className="notice">
                {keepsPrograms(igloo)
                  ? 'Finish work keeps your files, installed tools and running programs. Any other save point keeps files and tools only.'
                  : 'A save point keeps files and installed tools, not running programs.'}{' '}
                One taken while the igloo runs holds the files as they were at that moment, like after a power cut.
              </p>
              {!may.restore && <p className="page__hint">Save points are off for this igloo, in its settings or by its owner’s policies, so you can’t go back to one.</p>}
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
                          <span>{p.programs ? 'Saved with programs running' : savePointKind(p.kind)}</span>
                          {p.taken_at && <span>{when(new Date(p.taken_at))}</span>}
                          <span>{p.name}</span>
                        </span>
                      </div>
                      <div className="save-point__actions">
                        {(p.kind === 'base' ? may.reset : may.restore && deletable(p.kind)) && (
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
              <h3>Backups</h3>
            </>
          )}
          {!backups ? (
            <Skeleton label="Loading backups" />
          ) : (
            <>
              <p className="page__hint">{backupScheduleText(backups.schedule)}</p>
              {backups.backups.length > 0 && (
                <ul className="rows" aria-label="Backups" data-tour="backup-list">
                  {backups.backups.map((b) => (
                    <li key={b.volid} className="rows__split">
                      <div>
                        <span className="rows__title">{backupTitle(new Date(b.taken_at))}</span>
                        <span className="rows__meta">
                          <span>{Number((b.size_bytes / 2 ** 30).toFixed(1))} GB</span>
                          {b.verification && <span>{verifyText(b.verification)}</span>}
                        </span>
                      </div>
                      <div className="save-point__actions">
                        <Button onClick={() => pickBackup(b)} aria-label={`Restore ${backupTitle(new Date(b.taken_at))} in place`} data-tour="backup-restore">
                          Restore
                        </Button>
                        <Button variant="ghost" onClick={() => (setProblem(''), setBacking({ backup: b, verb: 'new' }))} aria-label={`Restore ${backupTitle(new Date(b.taken_at))} as a new igloo`} data-tour="backup-restore-new">
                          Restore as new
                        </Button>
                      </div>
                    </li>
                  ))}
                </ul>
              )}
            </>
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
export function useUnsaved(igloo: Pick<Igloo, 'id' | 'status'>) {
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
