import { Link, useOutletContext } from 'react-router'
import { getJSON, type Me } from '../api/client'
import { ButtonLink, EmptyState, ErrorState, Skeleton, StatusBadge } from '../components'
import { countsText, peopleText, reportByGroup, type LearningReportRow } from './learningView'
import './shell.css'
import { useLoad } from './useLoad'

/**
 * Admin → Learning → Completion (spec §29.3): by group and tutorial, who has
 * passed, who is part way and who is overdue, with average quiz scores.
 * learning.report shows what its scope reaches; a group's owners see theirs.
 */
export function LearningReport() {
  const me = useOutletContext<Me>()
  const loaded = useLoad(() => getJSON<{ rows: LearningReportRow[] }>('/api/admin/learning/report').then((r) => reportByGroup(r.rows)))
  return (
    <main className="page">
      <div className="page__section-header">
        <h1>Tutorial completion</h1>
        <span className="page__actions">
          {me.permissions.includes('learning.manage') && (
            <Link to="/admin/learning/tutorials" className="btn btn--secondary" data-tour="learning-tutorials">
              Tutorials
            </Link>
          )}
          <ButtonLink href="/api/admin/learning/report?format=csv" download data-tour="learning-report-csv">
            Download CSV
          </ButtonLink>
        </span>
      </div>
      <p className="page__hint">
        Each group’s members, with those of the groups nested under it, by tutorial: passes that still count, tutorials part way through, required training that is overdue,
        and the average of their last quiz scores.
      </p>
      {loaded.status === 'loading' && <Skeleton label="Loading the report" lines={6} />}
      {loaded.status === 'error' &&
        (loaded.error.status === 403 ? (
          <ErrorState title="You don’t have access to this report">It needs the learning.report permission, or owning a group.</ErrorState>
        ) : (
          <ErrorState title="Unable to load the report" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        ))}
      {loaded.status === 'ready' &&
        (loaded.data.length === 0 ? (
          <EmptyState title="No tutorials taken yet">Counts show here once people in the groups you can see start a tutorial, or a policy requires one.</EmptyState>
        ) : (
          <div data-tour="learning-report">
            {loaded.data.map((g) => (
              <section key={g.id} className="runtimes__usage" aria-labelledby={`learning-${g.id}`}>
                <h2 id={`learning-${g.id}`}>
                  {g.name} <span className="settings__help">{peopleText(g.members)}</span>
                </h2>
                <ul className="rows" aria-label={`Tutorials in ${g.name}`}>
                  {g.tutorials.map((t) => (
                    <li key={t.tutorial_id}>
                      <p className="rows__title">
                        {t.tutorial_title}
                        {t.overdue > 0 && <StatusBadge tone="danger">{`${t.overdue} overdue`}</StatusBadge>}
                      </p>
                      <p className="rows__meta">
                        {countsText(t).map((part) => (
                          <span key={part}>{part}</span>
                        ))}
                      </p>
                    </li>
                  ))}
                </ul>
              </section>
            ))}
          </div>
        ))}
    </main>
  )
}
