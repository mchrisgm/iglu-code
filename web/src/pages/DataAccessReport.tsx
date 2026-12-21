import { useState } from 'react'
import { Link } from 'react-router'
import { getJSON } from '../api/client'
import { ButtonLink, EmptyState, ErrorState, Select, Skeleton } from '../components'
import { reportBySource, reportPath, typeNames, type DataAccessReportRow, type DataSource, type ReportFilters } from './dataSourceView'
import { Environment, HolderMeta } from './DataSources'
import './shell.css'
import { useLoad } from './useLoad'

const environments = ['dev', 'test', 'uat', 'prod']
const classifications = ['public', 'internal', 'confidential', 'restricted']

/** Admin → Data sources → Access report: who can reach which source now, and how (spec §8.7). */
export function DataAccessReport() {
  const [filters, setFilters] = useState<ReportFilters>({ owner: '', classification: '', environment: '' })
  // Owners to filter by: everyone who owns a source, named as the catalogue names them.
  const sources = useLoad(() => getJSON<{ sources: DataSource[] }>('/api/admin/data-sources').then((r) => r.sources))
  const owners = new Map<string, string>()
  if (sources.status === 'ready') for (const s of sources.data) for (const o of s.owners) owners.set(o, s.people?.[o] ?? 'Unknown')
  const set = (patch: Partial<ReportFilters>) => setFilters({ ...filters, ...patch })
  return (
    <main className="page">
      <Link to="/admin/data-sources" className="page__back">
        All data sources
      </Link>
      <div className="page__section-header">
        <h1>Data access report</h1>
        <ButtonLink href={reportPath(filters, true)} download data-tour="data-report-csv">
          Download CSV
        </ButtonLink>
      </div>
      <p className="page__hint">Everyone who can reach each source now, how and why, with the last 30 days of traffic.</p>
      <div className="filters" role="search" aria-label="Filter the report" data-tour="data-report-filters">
        <Select label="Owner" value={filters.owner} onChange={(e) => set({ owner: e.target.value })}>
          <option value="">Anyone</option>
          {[...owners].sort((a, b) => a[1].localeCompare(b[1])).map(([id, name]) => (
            <option key={id} value={id}>
              {name}
            </option>
          ))}
        </Select>
        <Select label="Classification" value={filters.classification} onChange={(e) => set({ classification: e.target.value })}>
          <option value="">All</option>
          {classifications.map((c) => (
            <option key={c} value={c}>
              {c}
            </option>
          ))}
        </Select>
        <Select label="Environment" value={filters.environment} onChange={(e) => set({ environment: e.target.value })}>
          <option value="">All</option>
          {environments.map((e) => (
            <option key={e} value={e}>
              {e.toUpperCase()}
            </option>
          ))}
        </Select>
      </div>
      <ReportRows key={reportPath(filters)} path={reportPath(filters)} />
    </main>
  )
}

function ReportRows({ path }: { path: string }) {
  const loaded = useLoad(() => getJSON<{ rows: DataAccessReportRow[] }>(path).then((r) => reportBySource(r.rows)))
  if (loaded.status === 'loading') return <Skeleton label="Loading the report" lines={6} />
  if (loaded.status === 'error')
    return loaded.error.status === 403 ? (
      <ErrorState title="You don’t have access to the data access report">Reading it needs the data.report.read permission.</ErrorState>
    ) : (
      <ErrorState title="Unable to load the report" onRetry={loaded.retry}>
        Check your connection and try again.
      </ErrorState>
    )
  if (loaded.data.length === 0) return <EmptyState title="Nobody can reach these sources">Change the filters, or give access with a data access rule.</EmptyState>
  return (
    <div data-tour="data-report-rows">
      {loaded.data.map(({ source, holders }) => (
        <section key={source.slug} aria-labelledby={`report-${source.slug}`}>
          <h2 id={`report-${source.slug}`}>
            <Link to={`/admin/data-sources/${source.slug}`}>{source.name}</Link>
          </h2>
          <div className="rows__meta">
            <span>{typeNames[source.type]}</span>
            <Environment env={source.environment} />
            <span>{source.classification}</span>
            <span>Owners: {source.owners.map((o) => o.name).join(', ')}</span>
          </div>
          <ul className="rows" aria-label={`People who can reach ${source.name}`}>
            {holders.map((h) => (
              <li key={`${h.person.id}-${h.grant_id ?? h.via}-${h.mode}`}>
                <span className="rows__title">{h.person.name}</span>
                <HolderMeta h={h} />
              </li>
            ))}
          </ul>
        </section>
      ))}
    </div>
  )
}
