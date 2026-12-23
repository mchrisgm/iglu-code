import { Link } from 'react-router'
import { getJSON } from '../api/client'
import { EmptyState, ErrorState, Skeleton, StatusBadge, Time } from '../components'
import { dateFormat } from '../time'
import { guestBadge, type CollabSession } from './collabView'
import { looksInWords, stateBadge, type SharedView } from './sharedView'
import { useLoad } from './useLoad'
import './shared.css'

const clock = dateFormat({ timeStyle: 'short' }).format

type Site = { id: string; name: string; owner: string; exposure: 'private' | 'iglu_users' | 'firm'; address: string }

// A private site reaches others only through its igloo's project.
const reach = { private: 'Your project', iglu_users: 'People named', firm: 'Everyone at the firm' }
const day = dateFormat({ dateStyle: 'medium' }).format

/** Shared with me (spec §29): the sessions you are invited into (§12.19), the igloos you may look into (§12.14, §20) and the sites others host that you may open. */
export function SharedPage() {
  const loaded = useLoad(() =>
    Promise.all([getJSON<{ views: SharedView[] }>('/api/shared-with-me'), getJSON<{ sites: Site[] }>('/api/sites/shared'), getJSON<{ sessions: CollabSession[] }>('/api/collab-sessions')]).then(([{ views }, { sites }, { sessions }]) => ({ views, sites, sessions })),
  )
  return (
    <main className="page">
      <h1>Shared with me</h1>
      <p className="page__hint">Igloos you may work in or look into, and sites other people host that you may open.</p>
      {loaded.status === 'loading' && <Skeleton label="Loading what is shared with you" lines={4} />}
      {loaded.status === 'error' && (
        <ErrorState title="Unable to load what is shared with you" onRetry={loaded.retry}>
          Check your connection and try again.
        </ErrorState>
      )}
      {loaded.status === 'ready' && loaded.data.sessions.length + loaded.data.views.length + loaded.data.sites.length === 0 && (
        <EmptyState title="Nothing shared with you">When someone shares an igloo or a site with you, it appears here.</EmptyState>
      )}
      {loaded.status === 'ready' && loaded.data.sessions.length > 0 && (
        <section className="shared__list" aria-labelledby="shared-sessions">
          <h2 id="shared-sessions">Sessions</h2>
          <ul className="rows" aria-labelledby="shared-sessions" data-tour="shared-sessions">
            {loaded.data.sessions.map((x) => (
              <li key={x.id}>
                <div className="rows__title">
                  <Link to={`/sessions/${x.id}`} className="rows__long">
                    {x.igloo_name}
                  </Link>
                  {x.you && <StatusBadge tone={guestBadge(x.you).tone}>{guestBadge(x.you).label}</StatusBadge>}
                </div>
                <div className="rows__meta">
                  <span>From {x.owner.name}</span>
                  {x.you && <span>{x.you.role === 'pair' ? 'Pair' : 'Watch'}</span>}
                  {x.you && (
                    <span>
                      Ends <Time at={x.you.ends_at}>at {clock(new Date(x.you.ends_at))}</Time>
                    </span>
                  )}
                </div>
              </li>
            ))}
          </ul>
        </section>
      )}
      {loaded.status === 'ready' && loaded.data.views.length > 0 && (
        <section className="shared__list" aria-labelledby="shared-igloos">
          <h2 id="shared-igloos">Igloos</h2>
          <ul className="rows" aria-labelledby="shared-igloos" data-tour="shared-igloos">
            {loaded.data.views.map((v) => {
              const badge = stateBadge(v)
              return (
                <li key={v.id}>
                  <div className="rows__title">
                    <Link to={`/shared/${v.id}`} className="rows__long">
                      {v.igloo_name}
                    </Link>
                    <StatusBadge tone={badge.tone}>{badge.label}</StatusBadge>
                  </div>
                  <div className="rows__meta">
                    <span>From {v.owner_name}</span>
                    <span>{looksInWords(v)}</span>
                    <span>
                      Ends <Time at={v.expires_at}>{`on ${day(new Date(v.expires_at))}`}</Time>
                    </span>
                  </div>
                  {v.note && <p className="shared__note">{v.note}</p>}
                </li>
              )
            })}
          </ul>
        </section>
      )}
      {loaded.status === 'ready' && loaded.data.sites.length > 0 && (
        <section className="shared__list" aria-labelledby="shared-sites">
          <h2 id="shared-sites">Sites</h2>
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
        </section>
      )}
    </main>
  )
}
