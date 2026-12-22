import { Link } from 'react-router'
import { getJSON, type RuntimeGroupUse, type RuntimeIglooAtRisk, type RuntimeVersion } from '../api/client'
import { EmptyState, ErrorState, Skeleton, StatusBadge } from '../components'
import './shell.css'
import { endingSoon, langName, statusLabel, statusTone, usageByGroup } from './runtimeView'
import { useLoad } from './useLoad'
import { dateFormat } from '../time'

const day = dateFormat({ dateStyle: 'medium' }).format
const plural = new Intl.PluralRules('en')
const counted = (n: number, one: string, other: string) => `${n} ${plural.select(n) === 'one' ? one : other}`
const date = (d: string) => day(new Date(`${d}T00:00:00`))

type Report = { by_group: RuntimeGroupUse[]; at_risk: RuntimeIglooAtRisk[] }

const back = (
  <Link to="/admin/runtimes" className="page__back">
    All runtimes
  </Link>
)

/** Admin → Runtimes → Report: versions in use by group, igloos on deprecated or blocked versions, and end-of-life dates within 90 days (spec §12.22). */
export function RuntimeReport() {
  const loaded = useLoad(() =>
    Promise.all([getJSON<Report>('/api/admin/runtimes/report'), getJSON<{ runtimes: RuntimeVersion[] }>('/api/admin/runtimes')]).then(([report, list]) => ({
      report,
      runtimes: list.runtimes,
    })),
  )
  const now = new Date()
  return (
    <main className="page">
      {back}
      <h1>Runtime report</h1>
      <p className="page__hint">Which versions the igloos you can see have installed, and which need attention. Counts cover the people your role reaches.</p>
      {loaded.status === 'loading' && <Skeleton label="Loading the report" lines={6} />}
      {loaded.status === 'error' &&
        (loaded.error.status === 403 ? (
          <ErrorState title="You don’t have access to the runtime report">It needs the igloos.read_all permission.</ErrorState>
        ) : (
          <ErrorState title="Unable to load the report" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        ))}
      {loaded.status === 'ready' && (
        <>
          <section className="templates__group" aria-labelledby="report-risk" data-tour="runtime-report-risk">
            <h2 id="report-risk">On deprecated or blocked versions</h2>
            {loaded.data.report.at_risk.length === 0 ? (
              <EmptyState title="Nothing to move">No igloo has a deprecated or blocked version installed.</EmptyState>
            ) : (
              <ul className="rows" aria-label="Igloos on deprecated or blocked versions">
                {loaded.data.report.at_risk.map((a) => (
                  <li key={`${a.igloo_id} ${a.lang} ${a.version}`} className="templates__version">
                    <div className="rows__title">
                      <strong>{a.igloo_name}</strong>
                      <StatusBadge tone={statusTone[a.status]}>{`${langName(a.lang)} ${a.version} ${statusLabel[a.status].toLowerCase()}`}</StatusBadge>
                    </div>
                    <div className="rows__meta">
                      <span>{a.owner_name}</span>
                      {a.blocked_at && <span>Blocked since {day(new Date(a.blocked_at))}</span>}
                      {a.eol_date && <span>End of life {date(a.eol_date)}</span>}
                    </div>
                  </li>
                ))}
              </ul>
            )}
          </section>
          <section className="templates__group" aria-labelledby="report-eol" data-tour="runtime-report-eol">
            <h2 id="report-eol">End of life within 90 days</h2>
            {endingSoon(loaded.data.runtimes, now).length === 0 ? (
              <EmptyState title="No end of life coming up">No published version reaches its end of life in the next 90 days.</EmptyState>
            ) : (
              <ul className="rows" aria-label="End of life within 90 days">
                {endingSoon(loaded.data.runtimes, now).map((v) => (
                  <li key={`${v.lang} ${v.version}`} className="templates__version">
                    <div className="rows__title">
                      <strong>{`${langName(v.lang)} ${v.version}`}</strong>
                      <StatusBadge tone={statusTone[v.status]}>{statusLabel[v.status]}</StatusBadge>
                    </div>
                    <div className="rows__meta">
                      <span className="runtimes__eol--soon">
                        {v.days < 0 ? `Ended ${date(v.eol_date ?? '')}` : `Ends ${date(v.eol_date ?? '')}, ${counted(v.days, 'day', 'days')} left`}
                      </span>
                      <span>{counted(v.igloos, 'igloo', 'igloos')}</span>
                    </div>
                  </li>
                ))}
              </ul>
            )}
          </section>
          <section className="templates__group" aria-labelledby="report-groups" data-tour="runtime-report-groups">
            <h2 id="report-groups">In use by group</h2>
            {loaded.data.report.by_group.length === 0 ? (
              <EmptyState title="No versions in use yet">Igloos list here once runtimes are installed in them. An igloo counts in every group its owner belongs to.</EmptyState>
            ) : (
              usageByGroup(loaded.data.report.by_group).map((g) => (
                <div key={g.id} className="runtimes__usage">
                  <h3>{g.name}</h3>
                  <ul className="rows" aria-label={`Versions in use in ${g.name}`}>
                    {g.rows.map((r) => (
                      <li key={`${r.lang} ${r.version}`} className="rows__title">
                        <span>{`${langName(r.lang)} ${r.version}`}</span>
                        <span className="settings__help">{counted(r.igloos, 'igloo', 'igloos')}</span>
                      </li>
                    ))}
                  </ul>
                </div>
              ))
            )}
          </section>
        </>
      )}
    </main>
  )
}
