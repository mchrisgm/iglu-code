import { getJSON } from '../api/client'
import { EmptyState, ErrorState, Skeleton, StatusBadge } from '../components'
import { coverageFacts, coverageText, gbText, missingFirst, noneListed, type Coverage } from './backupsView'
import { useLoad } from './useLoad'
import { timeZone } from '../time'

const when = (iso: string) => new Date(iso).toLocaleString([], { timeZone: timeZone(), dateStyle: 'medium', timeStyle: 'short' })

/** Admin → Backups: which igloos have a recent backup, and what backups take (spec §15.3). */
export function AdminBackups() {
  const loaded = useLoad<Coverage>(() => getJSON<Coverage>('/api/admin/backups'))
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
      {loaded.status === 'ready' && <Report data={loaded.data} />}
    </main>
  )
}

function Report({ data }: { data: Coverage }) {
  if (!data.storage) return <EmptyState title="Backups are off">Choose the backup storage in Settings to start backing up igloos.</EmptyState>
  if (data.igloos.length === 0) return <EmptyState title="No igloos to back up">Igloos appear here once they are built.</EmptyState>
  return (
    <>
      <p className="page__hint">
        {coverageText(data.igloos)} Their backups on {data.storage} hold {gbText(data.total_bytes)}, counted before deduplication. Quarantined and practice igloos
        are not backed up.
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
      <ul className="rows" aria-label="Igloo backups" data-tour="backups-coverage">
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
    </>
  )
}
