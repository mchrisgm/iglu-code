import { useState } from 'react'
import { ApiError, getJSON, sendJSON } from '../api/client'
import type { components } from '../api/schema'
import { Button, Card, ErrorState, Skeleton, Time } from '../components'
import { ActionDialog, type Action } from './AdminHosting'
import { exposureNames, stateOf } from './hostingView'
import type { LiveIgloo } from './liveView'
import { useLoad } from './useLoad'
import { dateFormat } from '../time'

type Detail = components['schemas']['LiveIglooDetail']

const clock = dateFormat({ timeStyle: 'short' })

const kinds = { browser: { name: 'Browser', joins: 'in' }, tunnel: { name: 'Tunnel', joins: 'reaches' }, ssh: { name: 'Own editor or terminal', joins: 'over' }, desktop: { name: 'Remote desktop', joins: 'in' } }

/** Who is in the igloo now, from the snapshot, and closing a tunnel or an SSH connection (spec §19.5). */
export function DrawerSessions({ igloo: ig, permissions }: { igloo: LiveIgloo; permissions: string[] }) {
  // A closed one stays in the snapshot for some seconds.
  const [closing, setClosing] = useState<string[]>([])
  const [failed, setFailed] = useState(false)
  const close = (id: string) => {
    setFailed(false)
    setClosing((ids) => [...ids, id])
    sendJSON('DELETE', `/api/igloos/${ig.id}/tunnels/${id}`).catch((e: unknown) => {
      if (e instanceof ApiError && e.status === 404) return // closed already
      setClosing((ids) => ids.filter((x) => x !== id))
      setFailed(true)
    })
  }
  return (
    <Card title="Sessions" data-tour="live-drawer-sessions">
      <p className="live__muted">With more than one Iglu server, this lists only the browsers connected through one of them.</p>
      {failed && (
        <p className="notice notice--error" role="alert">
          Unable to close the connection. Check your connection and try again.
        </p>
      )}
      {ig.sessions.length === 0 ? (
        <p className="live__muted">Nobody has the igloo open in a browser, through a tunnel, over SSH or as a desktop now.</p>
      ) : (
        <ul className="rows" aria-label="Open sessions">
          {ig.sessions.map((s) => (
            <li key={s.id ?? `${s.app}-${s.since}`}>
              <div className="rows__title">
                {s.user} {kinds[s.kind].joins} {s.app}
              </div>
              <div className="rows__meta">
                <span>
                  {kinds[s.kind].name}, since <Time at={s.since} exact>{clock.format(new Date(s.since))}</Time>
                </span>
              </div>
              {s.id && permissions.includes('igloos.control') && (
                <div className="page__actions">
                  <Button variant="ghost" loading={closing.includes(s.id)} onClick={() => close(s.id!)} aria-label={s.kind === 'ssh' ? `Close the SSH connection of ${s.user}` : s.kind === 'desktop' ? `Close the desktop of ${s.user}` : `Close tunnel to ${s.app}`} data-tour="live-close-tunnel">
                    {s.kind === 'ssh' ? 'Close connection' : s.kind === 'desktop' ? 'Close desktop' : 'Close tunnel'}
                  </Button>
                </div>
              )}
            </li>
          ))}
        </ul>
      )}
    </Card>
  )
}

/** Attached data sources with this hour's connections, and hosted sites with their traffic and access log (spec §19.5). */
export function DrawerDataAndSites({ igloo: ig, permissions }: { igloo: LiveIgloo; permissions: string[] }) {
  const loaded = useLoad(() => getJSON<Detail>(`/api/admin/igloos/${ig.id}/live`))
  const [action, setAction] = useState<Action>()
  if (loaded.status === 'loading') return <Skeleton label="Loading data sources and sites" lines={4} />
  if (loaded.status === 'error')
    return (
      <ErrorState title="Can’t load data sources and sites" onRetry={loaded.retry}>
        Check your connection and try again.
      </ErrorState>
    )
  const { data, sites } = loaded.data
  return (
    <div className="igloo-page__columns">
      <Card title="Data sources" data-tour="live-drawer-data">
        {data.length === 0 ? (
          <p className="live__muted">No data sources are attached.</p>
        ) : (
          <ul className="rows" aria-label="Attached data sources">
            {data.map((d) => (
              <li key={d.slug}>
                <div className="rows__title">
                  <span className={`live__chip${d.prod ? ' live__chip--prod' : ''}`}>
                    {d.name}
                    {d.prod && <strong> PROD</strong>}
                  </span>
                </div>
                <div className="rows__meta">
                  {d.mode === 'read_write' ? 'Read and write' : 'Read only'} · {d.connections} {d.connections === 1 ? 'connection' : 'connections'} this hour
                  {d.open !== undefined && `, ${d.open} open now`}
                </div>
              </li>
            ))}
          </ul>
        )}
      </Card>
      <Card title="Hosted sites" data-tour="live-drawer-sites">
        {sites.length === 0 ? (
          <p className="live__muted">The igloo hosts no sites.</p>
        ) : (
          <ul className="rows" aria-label="Hosted sites">
            {sites.map((s) => (
              <li key={s.id}>
                <div className="rows__title">
                  {s.address ? (
                    <a href={s.address} target="_blank" rel="noopener noreferrer">
                      {s.name}
                    </a>
                  ) : (
                    s.name
                  )}
                </div>
                <div className="rows__meta">
                  {stateOf(s.state).label} · {exposureNames[s.exposure]} · {s.requests} {s.requests === 1 ? 'request' : 'requests'}, {s.errors} {s.errors === 1 ? 'error' : 'errors'} this hour
                </div>
                <div className="page__actions">
                  {permissions.includes('hosting.inspect') && (
                    <Button variant="ghost" onClick={() => setAction({ kind: 'inspect', site: s })}>
                      Inspect as admin
                    </Button>
                  )}
                  {permissions.includes('hosting.revoke_any') && (
                    <Button variant="ghost" onClick={() => setAction({ kind: 'revoke', site: s })} data-tour="live-revoke-site">
                      Revoke
                    </Button>
                  )}
                </div>
                {s.recent && (
                  <details className="live__access">
                    <summary>Last requests ({s.recent.length})</summary>
                    <p className="live__muted">Only those served by the Iglu server that answered; with several, others have the rest.</p>
                    {s.recent.length === 0 ? (
                      <p className="live__muted">No requests since Iglu last started.</p>
                    ) : (
                      <ol aria-label={`Last requests to ${s.name}, newest first`}>
                        {s.recent.map((r, i) => (
                          <li key={`${r.at}-${i}`}>
                            <Time at={r.at} exact>{clock.format(new Date(r.at))}</Time> {r.method} {r.path} {r.status} · {r.ms} ms · {r.viewer}
                          </li>
                        ))}
                      </ol>
                    )}
                  </details>
                )}
              </li>
            ))}
          </ul>
        )}
      </Card>
      {action && (
        <ActionDialog
          action={action}
          onClose={() => setAction(undefined)}
          onDone={() => {
            setAction(undefined)
            loaded.retry()
          }}
        />
      )}
    </div>
  )
}
