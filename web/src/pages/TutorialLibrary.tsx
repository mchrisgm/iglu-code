import { Link, useOutletContext } from 'react-router'
import { getJSON, type Me } from '../api/client'
import { EmptyState, ErrorState, Skeleton, StatusBadge } from '../components'
import './shell.css'
import { audienceWords, type AdminTutorialSummary } from './tutorialEditView'
import { useLoad } from './useLoad'
import { dateFormat } from '../time'

const day = dateFormat({ dateStyle: 'medium' }).format

/** Admin → Learning → Tutorials (spec §29.3 authoring): the built-in library, to duplicate, and the firm’s own tutorials, to edit. */
export function TutorialLibrary() {
  const me = useOutletContext<Me>()
  const loaded = useLoad(() => getJSON<{ tutorials: AdminTutorialSummary[] }>('/api/admin/tutorials').then((r) => r.tutorials))
  const report = me.permissions.includes('learning.report') || me.owns_groups
  return (
    <main className="page">
      {report && (
        <Link to="/admin/learning" className="page__back">
          Tutorial completion
        </Link>
      )}
      <div className="page__section-header">
        <h1>Tutorials</h1>
        <Link to="/admin/learning/tutorials/new" className="btn btn--primary" data-tour="tutorials-new">
          New tutorial
        </Link>
      </div>
      <p className="page__hint">
        Built-in tutorials come with Iglu and update with it: duplicate one to change it. Your own are published to everyone they are written for as soon as you save, or once a second
        approver agrees if Settings asks for one.
      </p>
      {loaded.status === 'loading' && <Skeleton label="Loading tutorials" lines={8} />}
      {loaded.status === 'error' &&
        (loaded.error.status === 403 ? (
          <ErrorState title="You don’t have access to the tutorial library">Writing tutorials needs the learning.manage permission.</ErrorState>
        ) : (
          <ErrorState title="Unable to load tutorials" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        ))}
      {loaded.status === 'ready' && <Library tutorials={loaded.data} />}
    </main>
  )
}

function Library({ tutorials }: { tutorials: AdminTutorialSummary[] }) {
  const own = tutorials.filter((t) => !t.builtin)
  const builtin = tutorials.filter((t) => t.builtin)
  return (
    <>
      <section aria-labelledby="tutorials-own">
        <h2 id="tutorials-own">Your tutorials</h2>
        {own.length === 0 ? (
          <EmptyState title="No tutorials of your own yet">Write one for your firm’s tools and rules, or duplicate a built-in one to change it.</EmptyState>
        ) : (
          <Rows tutorials={own} />
        )}
      </section>
      <section aria-labelledby="tutorials-builtin">
        <h2 id="tutorials-builtin">Built in</h2>
        <Rows tutorials={builtin} />
      </section>
    </>
  )
}

function Rows({ tutorials }: { tutorials: AdminTutorialSummary[] }) {
  return (
    <ul className="rows" data-tour="tutorials-list">
      {tutorials.map((t) => (
        <li key={t.id} className="rows__split">
          <div>
            <p className="rows__title">
              <Link to={`/admin/learning/tutorials/${encodeURIComponent(t.id)}`}>{t.title}</Link>
              {t.builtin && <StatusBadge tone="info">Built in</StatusBadge>}
            </p>
            <p className="rows__meta">
              <span className="rows__source">{t.id}</span>
              <span>Version {t.version}</span>
              <span>{t.duration_min} min</span>
              <span>For {t.audience.map((a) => audienceWords[a] ?? a).join(', ')}</span>
              {t.updated_at && <span>Published {day(new Date(t.updated_at))}</span>}
            </p>
          </div>
          {t.builtin && (
            <Link to={`/admin/learning/tutorials/new?from=${encodeURIComponent(t.id)}`} className="btn btn--secondary" aria-label={`Duplicate ${t.title}`} data-tour={`tutorials-duplicate-${t.id}`}>
              Duplicate
            </Link>
          )}
        </li>
      ))}
    </ul>
  )
}
