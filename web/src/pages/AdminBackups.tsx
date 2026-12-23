import { useEffect, useState } from 'react'
import { useOutletContext } from 'react-router'
import { ApiError, getJSON, sendJSON, type Me } from '../api/client'
import { Button, Dialog, EmptyState, ErrorState, Skeleton, StatusBadge, TextField } from '../components'
import {
  coverageFacts,
  coverageText,
  drillAsker,
  drillResult,
  drillText,
  gbText,
  missingFirst,
  noneListed,
  spanText,
  targetRows,
  type Coverage,
  type Drill,
  type Targets,
} from './backupsView'
import { useLoad } from './useLoad'
import { timeZone } from '../time'

const when = (iso: string) => new Date(iso).toLocaleString([], { timeZone: timeZone(), dateStyle: 'medium', timeStyle: 'short' })

const problem = (e: unknown) => (e instanceof ApiError && e.detail) || 'That did not work. Check your connection and try again.'

/** Admin → Backups: which igloos have a recent backup, whether backups come back, and the recovery targets (spec §15.3). */
export function AdminBackups() {
  const loaded = useLoad<Coverage>(() => getJSON<Coverage>('/api/admin/backups'))
  const { refresh } = loaded
  // While a drill runs, the page is read again every 5 seconds.
  const running = loaded.status === 'ready' && loaded.data.drills.some((d) => d.result === 'running')
  useEffect(() => {
    if (!running) return
    const timer = setInterval(refresh, 5000)
    return () => clearInterval(timer)
  }, [running, refresh])
  return (
    <main className="page">
      <h1>Backups</h1>
      {loaded.status === 'loading' && <Skeleton label="Loading backups" lines={6} />}
      {loaded.status === 'error' &&
        (loaded.error.status === 403 ? (
          <ErrorState title="You don’t have access to backups">{loaded.error.detail || 'Reading them needs backups.manage.'}</ErrorState>
        ) : (
          <ErrorState title="Unable to load backups" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        ))}
      {loaded.status === 'ready' && <Report data={loaded.data} refresh={refresh} />}
    </main>
  )
}

function Report({ data, refresh }: { data: Coverage; refresh: () => void }) {
  if (!data.storage) return <EmptyState title="Backups are off">Choose the backup storage in Settings to start backing up igloos.</EmptyState>
  if (data.igloos.length === 0) return <EmptyState title="No igloos to back up">Igloos appear here once they are built.</EmptyState>
  return (
    <>
      <p className="page__hint">
        {coverageText(data.igloos)} Their backups on {data.storage} hold {gbText(data.total_bytes)}, counted before deduplication.{' '}
        {data.verified_at ? `The backup storage last verified backups ${when(data.verified_at)}.` : 'The backup storage has verified none of them yet.'}
      </p>
      {data.unreachable_nodes.length > 0 && (
        <p className="notice notice--error" role="alert">
          Backups could not be listed through {data.unreachable_nodes.join(', ')}, so igloos there may show none.
        </p>
      )}
      {noneListed(data) && (
        <p className="notice">
          No backup is listed at all. If Proxmox shows some on {data.storage}, its API token lacks VM.Backup, and Proxmox leaves out what a token may not see. Run
          scripts/create-proxmox-role.sh again with the same arguments.
        </p>
      )}
      <RecoveryTargets targets={data.targets} onSaved={refresh} />
      <Drills drills={data.drills} canRun={data.igloos.some((i) => i.backups > 0)} onStarted={refresh} />
      <section aria-labelledby="backups-igloos">
        <h2 id="backups-igloos">Igloos</h2>
        <p className="page__hint">Quarantined and practice igloos are not backed up.</p>
        <ul className="rows" aria-labelledby="backups-igloos" data-tour="backups-coverage">
          {missingFirst(data.igloos).map((i) => (
            <li key={i.igloo_id} className="rows__split">
              <div className="rows__grow">
                <div className="rows__title">
                  <span>
                    {i.name} · {i.owner_name}
                  </span>
                </div>
                <div className="rows__meta">
                  {coverageFacts(i, when).map((f) => (
                    <span key={f}>{f}</span>
                  ))}
                </div>
              </div>
              <StatusBadge tone={i.missing || i.verification === 'failed' ? 'danger' : 'neutral'}>{i.missing ? 'No recent backup' : i.verification === 'failed' ? 'Verification failed' : 'Covered'}</StatusBadge>
            </li>
          ))}
        </ul>
      </section>
    </>
  )
}

/** How much work a disaster may cost and how soon igloos must be back, against what is measured. */
function RecoveryTargets({ targets, onSaved }: { targets: Targets; onSaved: () => void }) {
  const me = useOutletContext<Me>()
  const [editing, setEditing] = useState(false)
  return (
    <section aria-labelledby="backups-targets" data-tour="backups-targets">
      <h2 id="backups-targets">Recovery targets</h2>
      <ul className="rows" aria-labelledby="backups-targets">
        {targetRows(targets).map((t) => (
          <li key={t.name} className="rows__split">
            <div className="rows__grow">
              <div className="rows__title">
                <span>{t.name}</span>
              </div>
              <div className="rows__meta">
                <span>{t.target}</span>
                <span>{t.measured}</span>
              </div>
            </div>
            <StatusBadge tone={t.tone}>{t.badge}</StatusBadge>
          </li>
        ))}
      </ul>
      {me.permissions.includes('settings.manage') && (
        <div className="page__actions">
          <Button variant="ghost" onClick={() => setEditing(true)} data-tour="backups-targets-edit">
            Change targets
          </Button>
        </div>
      )}
      {editing && (
        <EditTargets
          targets={targets}
          onClose={() => setEditing(false)}
          onSaved={() => {
            setEditing(false)
            onSaved()
          }}
        />
      )}
    </section>
  )
}

const hours = (typed: string) => (/^\d{1,4}$/.test(typed) && Number(typed) >= 1 && Number(typed) <= 8760 ? Number(typed) : undefined)

function EditTargets({ targets, onClose, onSaved }: { targets: Targets; onClose: () => void; onSaved: () => void }) {
  const [point, setPoint] = useState(String(targets.rpo_hours))
  const [time, setTime] = useState(String(targets.rto_hours))
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const rpo_hours = hours(point.trim())
  const rto_hours = hours(time.trim())
  const wrong = 'Enter a whole number of hours from 1 to 8760.'
  const save = () => {
    setBusy(true)
    setError('')
    sendJSON('PUT', '/api/admin/dr-targets', { rpo_hours, rto_hours }).then(onSaved, (e: unknown) => {
      setBusy(false)
      setError(problem(e))
    })
  }
  return (
    <Dialog
      open
      onClose={onClose}
      title="Change recovery targets"
      footer={
        <>
          <Button variant="ghost" onClick={onClose}>
            Cancel
          </Button>
          <Button onClick={save} loading={busy} disabled={!rpo_hours || !rto_hours}>
            Save targets
          </Button>
        </>
      }
    >
      {error && (
        <p className="notice notice--error" role="alert">
          {error}
        </p>
      )}
      <TextField
        label="Recovery point, in hours"
        inputMode="numeric"
        value={point}
        onChange={(e) => setPoint(e.target.value)}
        error={rpo_hours ? undefined : wrong}
        help="The most work that losing the cluster may cost."
      />
      <TextField
        label="Recovery time, in hours"
        inputMode="numeric"
        value={time}
        onChange={(e) => setTime(e.target.value)}
        error={rto_hours ? undefined : wrong}
        help="How soon an igloo must work again after that."
      />
    </Dialog>
  )
}

/** Restore drills: the last one in full, earlier ones in a line each. */
function Drills({ drills, canRun, onStarted }: { drills: Drill[]; canRun: boolean; onStarted: () => void }) {
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const start = () => {
    setBusy(true)
    setError('')
    sendJSON('POST', '/api/admin/backups/drill')
      .then(onStarted, (e: unknown) => setError(problem(e)))
      .finally(() => setBusy(false))
  }
  return (
    <section aria-labelledby="backups-drills" data-tour="backups-drills">
      <h2 id="backups-drills">Restore drills</h2>
      <p className="page__hint">
        A drill restores the newest backups of three igloos picked at random, apart from everything else, checks that each starts and that its work folder can be
        read, and deletes them again. The igloos themselves are not touched.
      </p>
      {error && (
        <p className="notice notice--error" role="alert">
          {error}
        </p>
      )}
      {drills.length === 0 ? (
        <p>No drill has run yet. The first starts by itself once an igloo has a backup, unless drills are off in Settings.</p>
      ) : (
        <ul className="rows" aria-labelledby="backups-drills">
          {drills.map((d, n) => (
            <li key={d.id} className="rows__split">
              <div className="rows__grow">
                <div className="rows__title">
                  <span>{when(d.at)}</span>
                </div>
                <div className="rows__meta">
                  <span>{drillText(d)}</span>
                  <span>{drillAsker(d)}</span>
                </div>
                {n === 0 &&
                  d.samples.map((s) => (
                    <div key={`${s.igloo_name} ${s.backup_at}`} className="rows__meta">
                      <span>
                        {s.igloo_name}, backup of {when(s.backup_at)}
                      </span>
                      <span>
                        {drillResult(s.result).label}
                        {s.seconds !== undefined && ` after ${spanText(s.seconds)}`}
                        {s.detail && `: ${s.detail}`}
                      </span>
                    </div>
                  ))}
              </div>
              <StatusBadge tone={drillResult(d.result).tone}>{drillResult(d.result).label}</StatusBadge>
            </li>
          ))}
        </ul>
      )}
      <div className="page__actions">
        <Button variant="ghost" onClick={start} loading={busy} disabled={!canRun || drills[0]?.result === 'running'} data-tour="backups-drill-run">
          Run a drill now
        </Button>
      </div>
    </section>
  )
}
