import { Link } from 'react-router'
import { getJSON, type CodeQualityBlockCount } from '../api/client'
import { EmptyState, ErrorState, Skeleton } from '../components'
import './shell.css'
import { blocksByGroup } from './codeQualityView'
import { useLoad } from './useLoad'
import { dateFormat } from '../time'

const day = dateFormat({ dateStyle: 'medium' }).format
const date = (d: string) => day(new Date(`${d}T00:00:00`))
const plural = new Intl.PluralRules('en')
const commits = (n: number) => `${n} blocked ${plural.select(n) === 'one' ? 'commit' : 'commits'}`

/** Admin → Code quality → Report: commits the firm's checks stopped in enforce mode, by group and week; counts only (spec §12.21). */
export function CodeQualityReport() {
  const loaded = useLoad(() => getJSON<{ since: string; rows: CodeQualityBlockCount[] }>('/api/admin/code-quality/report'))
  return (
    <main className="page">
      <Link to="/admin/code-quality" className="page__back">
        All code-quality profiles
      </Link>
      <h1>Blocked commits</h1>
      <p className="page__hint">
        Commits the firm’s checks stopped in enforce mode, by week and by the groups of the person committing. Counts only: Iglu never sees the code. Counts cover the people your role reaches.
      </p>
      {loaded.status === 'loading' && <Skeleton label="Loading the report" lines={6} />}
      {loaded.status === 'error' &&
        (loaded.error.status === 403 ? (
          <ErrorState title="You don’t have access to this report">It needs the igloos.read_all permission.</ErrorState>
        ) : (
          <ErrorState title="Unable to load the report" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        ))}
      {loaded.status === 'ready' && (
        <section className="templates__group" aria-labelledby="blocks-groups" data-tour="code-quality-report">
          <h2 id="blocks-groups">Since {date(loaded.data.since)}</h2>
          {loaded.data.rows.length === 0 ? (
            <EmptyState title="No commits blocked">Nothing was blocked in the last 12 weeks. Blocks count here once a policy sets code-quality checks to enforce.</EmptyState>
          ) : (
            blocksByGroup(loaded.data.rows).map((g) => (
              <div key={g.id} className="runtimes__usage">
                <h3>
                  {g.name} <span className="settings__help">{commits(g.total)}</span>
                </h3>
                <ul className="rows" aria-label={`Blocked commits in ${g.name} by week`}>
                  {g.weeks.map((w) => (
                    <li key={w.week} className="rows__title">
                      <span>Week of {date(w.week)}</span>
                      <span className="settings__help">{commits(w.blocks)}</span>
                    </li>
                  ))}
                </ul>
              </div>
            ))
          )}
        </section>
      )}
    </main>
  )
}
