import { useEffect, useState } from 'react'
import type { components } from '../api/schema'
import { ApiError, getJSON, readStream } from '../api/client'
import { Button, Card, ErrorState, LineChart, Skeleton } from '../components'
import { Usage } from './IglooPage'
import { bytesText, liveCharts, percentText, samplesKept, type StatsSample } from './iglooPageView'
import { splitLines } from './liveLogs'
import { dateFormat } from '../time'

type Processes = components['schemas']['IglooProcesses']

const clock = dateFormat({ timeStyle: 'medium' }).format

/**
 * The drawer's charts (spec §19.5): every 5 seconds from the igloo's agent
 * while it answers, else the Proxmox charts.
 */
export function DrawerCharts({ id, running }: { id: string; running: boolean }) {
  const [samples, setSamples] = useState<StatsSample[]>([])
  const [fallback, setFallback] = useState(!running)
  const [ended, setEnded] = useState(false)
  useEffect(() => {
    if (!running) return
    const ctl = new AbortController()
    void (async () => {
      try {
        const res = await readStream(`/api/admin/igloos/${id}/stats`, ctl.signal)
        const reader = res.body!.pipeThrough(new TextDecoderStream()).getReader()
        let rest = ''
        let heard = false
        for (;;) {
          const { value, done } = await reader.read()
          if (done) break
          const [got, left] = splitLines<StatsSample>(rest + value)
          rest = left
          if (got.length) {
            heard = true
            setSamples((s) => [...s, ...got].slice(-samplesKept))
          }
        }
        // Once the agent has answered, its charts stay on screen; a silent agent gives way to Proxmox.
        if (!ctl.signal.aborted) (heard ? setEnded : setFallback)(true)
      } catch {
        // Aborted on close, refused or unreachable: the Proxmox charts answer instead.
        if (!ctl.signal.aborted) setFallback(true)
      }
    })()
    return () => ctl.abort()
  }, [id, running])

  if (fallback) return <Usage id={id} />
  return (
    <section className="igloo-page__usage" aria-labelledby="drawer-usage" data-tour="live-drawer-charts">
      <div className="igloo-page__section-head">
        <h2 id="drawer-usage">Usage</h2>
        <p className="igloo-page__muted">{ended ? 'The igloo’s agent stopped sending; reopen to try again' : 'Every 5 seconds, from the igloo'}</p>
      </div>
      {samples.length < 2 ? (
        <Skeleton label="Asking the igloo’s agent" lines={6} />
      ) : (
        <div className="igloo-page__charts">
          {liveCharts(samples).map((c) => (
            <Card key={c.title}>
              <LineChart title={c.title} times={samples.map((s) => s.ts)} series={c.series} max={c.max} format={c.format} formatTime={clock} />
            </Card>
          ))}
        </div>
      )}
    </section>
  )
}

/** Asks a running igloo's agent, again on load(); what it last answered stays while it is asked. */
function useAgent<T>(path: string) {
  const [state, setState] = useState<{ got?: T; error?: ApiError; loading: boolean }>({ loading: true })
  const load = () => {
    setState((s) => ({ ...s, loading: true }))
    getJSON<T>(path).then(
      (got) => setState({ got, loading: false }),
      (e: unknown) => setState((s) => ({ ...s, error: e instanceof ApiError ? e : new ApiError(0), loading: false })),
    )
  }
  useEffect(load, [path])
  return { ...state, load }
}

/** The ports the igloo listens on, with the process behind each, for whoever may open the drawer (spec §19.5). */
export function DrawerPorts({ id }: { id: string }) {
  const { got, error, loading, load } = useAgent<{ ports: components['schemas']['IglooPort'][] }>(`/api/admin/igloos/${id}/ports`)
  return (
    <Card title="Listening ports" data-tour="live-drawer-ports">
      {!got ? (
        error ? (
          <ErrorState title="Can’t list the ports" onRetry={load}>
            {error.detail || 'Check your connection and try again.'}
          </ErrorState>
        ) : (
          <Skeleton label="Listing the ports" lines={2} />
        )
      ) : (
        <>
          {got.ports.length === 0 ? (
            <p className="igloo-page__muted">Nothing is listening.</p>
          ) : (
            <ul className="live-drawer__ports" aria-label="Listening ports">
              {got.ports.map((p) => (
                <li key={`${p.address}:${p.port}`}>
                  <code>
                    {p.address.includes(':') ? `[${p.address}]` : p.address}:{p.port}
                  </code>{' '}
                  {p.process || 'unknown process'}
                </li>
              ))}
            </ul>
          )}
          {error && (
            <p className="notice notice--error" role="alert">
              {error.detail || 'Unable to list the ports again. Check your connection and try again.'}
            </p>
          )}
          <Button variant="ghost" loading={loading} onClick={load}>
            Refresh
          </Button>
        </>
      )}
    </Card>
  )
}

/** The igloo's busiest processes, from its agent (spec §19.5). */
export function DrawerProcesses({ id }: { id: string }) {
  const { got: ps, error, loading, load } = useAgent<Processes>(`/api/admin/igloos/${id}/processes`)
  return (
    <Card title="Processes" className="live-drawer__processes" data-tour="live-drawer-processes">
      {!ps ? (
        error ? (
          <ErrorState title="Can’t list the processes" onRetry={load}>
            {error.detail || 'Check your connection and try again.'}
          </ErrorState>
        ) : (
          <Skeleton label="Listing the processes" lines={6} />
        )
      ) : (
        <>
          <ol className="rows live-drawer__processes-list" aria-label="Busiest processes over the last second">
            {ps.processes.map((p) => (
              <li key={p.pid}>
                <code className="live-drawer__command">{p.command}</code>
                <span className="igloo-page__muted">
                  {[p.user, `${percentText(p.cpu)} CPU`, bytesText(p.memory), `PID ${p.pid}`].join(' · ')}
                </span>
              </li>
            ))}
          </ol>
          {error && (
            <p className="notice notice--error" role="alert">
              {error.detail || 'Unable to list the processes again. Check your connection and try again.'}
            </p>
          )}
          <Button variant="ghost" loading={loading} onClick={load}>
            Refresh
          </Button>
        </>
      )}
    </Card>
  )
}
