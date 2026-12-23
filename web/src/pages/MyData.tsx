import { Fragment } from 'react'
import { Link } from 'react-router'
import { getJSON } from '../api/client'
import { EmptyState, ErrorState, Skeleton, StatusBadge } from '../components'
import { holdLabels, periodText, type MyData as MyDataT } from './privacyView'
import { PersonalDataExport } from './PersonalDataExport'
import { useLoad } from './useLoad'

/** My data (spec §21.1): what Iglu holds about you, the monitoring on your igloos, how long things are kept, and where. */
export function MyData() {
  const loaded = useLoad(() => getJSON<MyDataT>('/api/me/data'))
  return (
    <main className="page">
      <Link to="/profile" className="page__back">
        Profile
      </Link>
      <h1>My data</h1>
      <p className="page__hint">What Iglu holds about you, what is watched on your igloos, and how long it is kept.</p>
      {loaded.status === 'loading' && <Skeleton label="Loading your data" lines={8} />}
      {loaded.status === 'error' && (
        <ErrorState title="Unable to load your data" onRetry={loaded.retry}>
          Check your connection and try again.
        </ErrorState>
      )}
      {loaded.status === 'ready' && <MyDataBody data={loaded.data} />}
    </main>
  )
}

function MyDataBody({ data }: { data: MyDataT }) {
  return (
    <>
      <section aria-labelledby="holds-heading" data-tour="my-data-holds">
        <h2 id="holds-heading">What Iglu holds about you</h2>
        <dl className="facts">
          {holdLabels.map(([key, label]) => (
            <Fragment key={key}>
              <dt>{label}</dt>
              <dd>{(data.holds[key] ?? 0).toLocaleString('en-GB')}</dd>
            </Fragment>
          ))}
        </dl>
        <p className="settings__help">Download all of it as JSON with a readable summary. Command logs are never part of your own download.</p>
        <div>
          <PersonalDataExport path="/api/me/data/export" data-tour="my-data-download">
            Download my data
          </PersonalDataExport>
        </div>
      </section>
      <section aria-labelledby="monitoring-heading" data-tour="my-data-monitoring">
        <h2 id="monitoring-heading">Monitoring on your igloos</h2>
        <p className="settings__help">
          People who run Iglu see each igloo’s state and resource use in the live console. Opening an igloo’s workspace logs needs a reason, is audited,
          and you are told unless it is part of a security investigation.
        </p>
        {data.igloos.length === 0 ? (
          <EmptyState title="No igloos">Nothing is monitored until you have an igloo.</EmptyState>
        ) : (
          <ul className="rows">
            {data.igloos.map((ig) => (
              <li key={ig.igloo_id}>
                <div className="rows__title">
                  <Link to={`/igloos/${ig.igloo_id}`}>{ig.name}</Link>
                  <StatusBadge tone={ig.command_audit === 'off' ? 'neutral' : 'info'}>
                    {ig.command_audit === 'off' ? 'Commands not recorded' : 'Commands recorded'}
                  </StatusBadge>
                  {ig.session_recording !== 'off' && <StatusBadge tone="info">Desktop sessions recorded</StatusBadge>}
                </div>
                <div className="rows__meta">
                  {ig.log_reads === 0
                    ? 'You have not been told of an admin opening its workspace logs'
                    : `You were told of admins opening its workspace logs ${ig.log_reads} time${ig.log_reads === 1 ? '' : 's'}`}
                </div>
              </li>
            ))}
          </ul>
        )}
      </section>
      <section aria-labelledby="retention-heading" data-tour="my-data-retention">
        <h2 id="retention-heading">How long data is kept</h2>
        <dl className="facts">
          {data.retention.map((p) => (
            <Fragment key={p.key}>
              <dt>{p.label}</dt>
              <dd>{periodText(p)}</dd>
            </Fragment>
          ))}
        </dl>
      </section>
      <section aria-labelledby="locations-heading" data-tour="my-data-locations">
        <h2 id="locations-heading">Where data is stored</h2>
        {data.locations.length === 0 ? (
          <p className="page__hint">The firm has not listed where its data is stored yet.</p>
        ) : (
          <dl className="facts">
            {data.locations.map((l) => (
              <Fragment key={l.store}>
                <dt>{l.store}</dt>
                <dd>{l.location}</dd>
              </Fragment>
            ))}
          </dl>
        )}
        {data.notice_url ? (
          <p>
            <a href={data.notice_url} target="_blank" rel="noreferrer" data-tour="my-data-notice">
              Read the firm’s privacy notice
            </a>
          </p>
        ) : (
          <p className="page__hint">The firm has not linked its privacy notice yet.</p>
        )}
      </section>
    </>
  )
}
