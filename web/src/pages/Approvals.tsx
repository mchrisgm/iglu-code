import { Link } from 'react-router'
import { ApiError, getJSON } from '../api/client'
import { EmptyState, ErrorState, Skeleton, StatusBadge, Time } from '../components'
import { approvalKinds, approvalTitle, type Approval } from './approvalsView'
import { useLoad } from './useLoad'
import { dateFormat } from '../time'

const when = dateFormat({ dateStyle: 'medium', timeStyle: 'short' }).format

/** My approvals (spec §16.2, §28): everything that waits for this person's decision, oldest first. */
export function Approvals() {
  const loaded = useLoad(() => getJSON<{ approvals: Approval[] }>('/api/approvals'))
  return (
    <main className="page">
      <h1>My approvals</h1>
      <p className="page__hint">
        What waits for your decision, oldest first. Open one to see the details and decide. <Link to="/approvals/downloads">Downloads you have decided</Link> are kept too.
      </p>
      {loaded.status === 'loading' && <Skeleton label="Loading your approvals" lines={5} />}
      {loaded.status === 'error' && (
        <ErrorState title="Unable to load your approvals" onRetry={loaded.retry}>
          {(loaded.error instanceof ApiError && loaded.error.detail) || 'Check your connection and try again.'}
        </ErrorState>
      )}
      {loaded.status === 'ready' &&
        (loaded.data.approvals.length === 0 ? (
          <EmptyState title="Nothing to decide">When someone asks for something only you or your group can allow, it appears here.</EmptyState>
        ) : (
          <ul className="rows" aria-label="Waiting for your decision" data-tour="approvals">
            {loaded.data.approvals.map((a) => (
              <li key={a.kind + a.id}>
                <div className="rows__title">
                  <Link to={a.link}>{approvalTitle(a)}</Link>
                  <StatusBadge tone="neutral">{approvalKinds[a.kind]}</StatusBadge>
                </div>
                <div className="rows__meta">
                  {a.reason && <span>“{a.reason}”</span>}
                  <span>
                    Asked <Time at={a.created_at}>{when(new Date(a.created_at))}</Time>
                  </span>
                </div>
              </li>
            ))}
          </ul>
        ))}
    </main>
  )
}
