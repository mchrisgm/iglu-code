import { getJSON } from '../api/client'
import type { components } from '../api/schema'
import { ErrorState, Skeleton, StatusBadge, Time } from '../components'
import { checkName, databaseRole, serverRole, workerName } from './systemView'
import './shell.css'
import { useLoad } from './useLoad'
import { dateFormat } from '../time'

type Status = components['schemas']['SystemStatus']

const dateTime = dateFormat({ dateStyle: 'medium', timeStyle: 'medium' })
const when = (at?: string) => (at ? <Time at={at}>{dateTime.format(new Date(at))}</Time> : 'never')

/** Admin → System status: what /readyz checks, with causes, the versions in use and each background worker (spec §19.1). */
export function SystemStatus() {
  const loaded = useLoad(() => getJSON<Status>('/api/admin/system-status'))

  return (
    <main className="page">
      <div className="page__section-header">
        <h1>System status</h1>
      </div>
      <p className="page__hint">The checks behind /readyz, run now by the Iglu server that answered, the servers that share its database, and the background workers.</p>
      <p>
        {/* A page of the server's, not of the app, so a plain link. */}
        <a href="/api/docs">API reference</a>
      </p>
      {loaded.status === 'loading' && <Skeleton label="Loading the system status" lines={8} />}
      {loaded.status === 'error' &&
        (loaded.error.status === 403 ? (
          <ErrorState title="You don’t have access to the system status">{loaded.error.detail || 'Reading it needs the system.read permission.'}</ErrorState>
        ) : (
          <ErrorState title="Unable to load the system status" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        ))}
      {loaded.status === 'ready' && (
        <>
          <h2>Checks</h2>
          <ul className="rows" aria-label="Checks" data-tour="system-checks">
            {loaded.data.checks.map((c) => (
              <li key={c.name} className="rows__split">
                <div className="rows__grow">
                  <div className="rows__title">
                    <span>{checkName(c.name)}</span>
                  </div>
                  {c.error && <div className="rows__meta">{c.error}</div>}
                </div>
                <StatusBadge tone={c.ok ? 'info' : 'danger'}>{c.ok ? 'Working' : 'Failing'}</StatusBadge>
              </li>
            ))}
          </ul>
          <h2>Iglu servers</h2>
          <p className="page__hint">The server that leads does the work that must be done once. When it stops or goes silent, one that stands by takes over within 20 seconds.</p>
          <ul className="rows" aria-label="Iglu servers" data-tour="system-servers">
            {loaded.data.servers.map((s) => (
              <li key={`${s.host} ${s.started_at}`} className="rows__split">
                <div className="rows__grow">
                  <div className="rows__title">
                    <span>{s.host}</span>
                  </div>
                  <div className="rows__meta">
                    {s.here && <span>Answered this page</span>}
                    <span>{s.version}</span>
                    <span>Running since: {when(s.started_at)}</span>
                    {s.role === 'lost' && <span>Last heard from: {when(s.seen_at)}</span>}
                    {s.failing.length > 0 && <span>Workers with a problem: {s.failing.map(workerName).join(', ')}</span>}
                  </div>
                </div>
                <StatusBadge tone={serverRole[s.role].tone}>{serverRole[s.role].label}</StatusBadge>
              </li>
            ))}
          </ul>
          <h2>Background workers</h2>
          <ul className="rows" aria-label="Background workers" data-tour="system-workers">
            {loaded.data.workers.map((w) => (
              <li key={w.name} className="rows__split">
                <div className="rows__grow">
                  <div className="rows__title">
                    <span>{workerName(w.name)}</span>
                  </div>
                  <div className="rows__meta">
                    <span>Last good run: {when(w.ok_at)}</span>
                    <span>Last heartbeat: {when(w.beat_at)}</span>
                    {w.error && <span>Last error: {w.error}</span>}
                  </div>
                </div>
                <StatusBadge tone={w.alive ? 'info' : 'danger'}>{w.alive ? 'Alive' : 'Silent'}</StatusBadge>
              </li>
            ))}
          </ul>
          <h2>Versions</h2>
          <dl className="facts" data-tour="system-versions">
            <dt>Iglu</dt>
            <dd>{loaded.data.version}</dd>
            <dt>Database role</dt>
            <dd>{databaseRole[loaded.data.database_role]}</dd>
            <dt>Igloo agents</dt>
            <dd>
              {loaded.data.agents.length === 0
                ? 'No igloo has reported one yet.'
                : loaded.data.agents.map((a) => `${a.version} (${a.igloos} ${a.igloos === 1 ? 'igloo' : 'igloos'})`).join(', ')}
            </dd>
            <dt>code-server by template</dt>
            <dd>
              {loaded.data.templates.length === 0
                ? 'No templates are registered.'
                : loaded.data.templates.map((t) => `${t.id} ${t.version}: ${t.code_server || 'not recorded'}`).join(', ')}
            </dd>
          </dl>
        </>
      )}
    </main>
  )
}
