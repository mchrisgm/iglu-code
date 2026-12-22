import { getJSON } from '../api/client'
import { EmptyState, ErrorState, Skeleton, StatusBadge } from '../components'
import { useLoad } from './useLoad'

type Site = { id: string; name: string; owner: string; exposure: 'private' | 'iglu_users' | 'firm'; address: string }

// A private site reaches others only through its igloo's project.
const reach = { private: 'Your project', iglu_users: 'People named', firm: 'Everyone at the firm' }

/** Shared with me (spec §29): the sites others have shared that you may open. Shared files come with Windows storage (P2). */
export function SharedPage() {
  const loaded = useLoad(() => getJSON<{ sites: Site[] }>('/api/sites/shared'))
  return (
    <main className="page">
      <h1>Shared with me</h1>
      <p className="page__hint">Sites other people host that you may open.</p>
      {loaded.status === 'loading' && <Skeleton label="Loading shared sites" lines={4} />}
      {loaded.status === 'error' && (
        <ErrorState title="Unable to load shared sites" onRetry={loaded.retry}>
          Check your connection and try again.
        </ErrorState>
      )}
      {loaded.status === 'ready' &&
        (loaded.data.sites.length === 0 ? (
          <EmptyState title="Nothing shared with you">When someone shares a site with you, it appears here.</EmptyState>
        ) : (
          <ul className="rows" aria-label="Sites shared with you" data-tour="shared-list">
            {loaded.data.sites.map((s) => (
              <li key={s.id}>
                <div className="rows__title">
                  <a href={s.address} target="_blank" rel="noopener noreferrer">
                    {s.name}
                  </a>
                  <StatusBadge tone="neutral">{reach[s.exposure]}</StatusBadge>
                </div>
                <div className="rows__meta">
                  <span>From {s.owner}</span>
                </div>
              </li>
            ))}
          </ul>
        ))}
    </main>
  )
}
