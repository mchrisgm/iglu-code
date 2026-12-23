import { useState } from 'react'
import { Link } from 'react-router'
import { ApiError, getJSON, sendJSON } from '../api/client'
import { Button, EmptyState, ErrorState, Skeleton, StatusBadge, Time } from '../components'
import { dateFormat } from '../time'
import { agentRolloutState, agentStage, canStart, type AgentRollout, type AgentRollouts as Rollouts } from './upgradeView'
import { useLoad } from './useLoad'

const dateTime = dateFormat({ dateStyle: 'medium', timeStyle: 'short' })
const when = (at: string) => <Time at={at}>{dateTime.format(new Date(at))}</Time>
const plural = new Intl.PluralRules('en')
const igloos = (n: number) => `${n} ${plural.select(n) === 'one' ? 'igloo' : 'igloos'}`

/** Admin → Upgrades → Agent rollout (spec §15.4): which agents igloos run, and the staged rollout of the one that came with Iglu. */
export function AgentRollouts() {
  const loaded = useLoad(() => getJSON<Rollouts>('/api/admin/agent-rollouts'))
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const act = (path: string, what: string, body?: object) => {
    setBusy(true)
    setError('')
    sendJSON('POST', `/api/admin/agent-rollouts${path}`, body)
      .then(loaded.refresh, (e: unknown) => setError((e instanceof ApiError && e.detail) || `Unable to ${what} the rollout. Check your connection and try again.`))
      .finally(() => setBusy(false))
  }

  return (
    <section aria-labelledby="agent-rollout" data-tour="upgrades-agents">
      <div className="page__section-header">
        <h2 id="agent-rollout">Agent rollout</h2>
        {loaded.status === 'ready' && canStart(loaded.data) && (
          <Button onClick={() => act('', 'start')} loading={busy} data-tour="upgrades-agent-start">
            Roll out {loaded.data.version}
          </Button>
        )}
      </div>
      <p className="page__hint">
        Iglu brings a signed agent for igloos. It reaches 5% of the running igloos, then 25%, then all of them, and pauses by itself when more than 2% of the igloos it reached
        have no working agent. The agent restarts only itself, so work in the igloo goes on. A stopped igloo gets it after its next start.
      </p>
      {error && (
        <p className="notice notice--error" role="alert">
          {error}
        </p>
      )}
      {loaded.status === 'loading' && <Skeleton label="Loading the agents" lines={4} />}
      {loaded.status === 'error' && (
        <ErrorState title="Unable to load the agents" onRetry={loaded.retry}>
          Check your connection and try again.
        </ErrorState>
      )}
      {loaded.status === 'ready' && (
        <>
          {loaded.data.hold && (
            <p className="notice" role="status">
              No igloo is updated now: {loaded.data.hold}
            </p>
          )}
          {loaded.data.version === '' && <p className="notice">This Iglu came with no signed agent, so there is nothing to roll out. Igloos get a new agent when they are made from a newer template.</p>}
          {loaded.data.rollouts.length === 0 ? (
            <EmptyState title="No rollout yet">Igloos keep the agent of their template until you roll out a newer one.</EmptyState>
          ) : (
            <ul className="rows" aria-label="Agent rollouts">
              {loaded.data.rollouts.map((r) => (
                <Rollout key={r.version} rollout={r} busy={busy} act={act} />
              ))}
            </ul>
          )}
          {loaded.data.failures.length > 0 && (
            <>
              <h3>Igloos without a working new agent</h3>
              <ul className="rows" aria-label="Igloos without a working new agent" data-tour="upgrades-agent-failures">
                {loaded.data.failures.map((f) => (
                  <li key={f.igloo_id}>
                    <div className="rows__title">
                      <Link to={`/igloos/${f.igloo_id}`}>{f.name}</Link>
                    </div>
                    <div className="rows__meta">
                      <span>{f.owner}</span>
                      <span>{when(f.at)}</span>
                      <span>{f.error}</span>
                    </div>
                  </li>
                ))}
              </ul>
            </>
          )}
          <h3>Agents in use</h3>
          {loaded.data.agents.length === 0 ? (
            <p>No igloo has reported one yet.</p>
          ) : (
            <ul className="rows" aria-label="Agents in use">
              {loaded.data.agents.map((a) => (
                <li key={`${a.version} ${a.protocol}`}>
                  <div className="rows__title">
                    <span>{a.version}</span>
                    {!a.supported && <StatusBadge tone="danger">Too old</StatusBadge>}
                  </div>
                  <div className="rows__meta">
                    <span>{igloos(a.igloos)}</span>
                    <span>Protocol {a.protocol}</span>
                    {!a.supported && <span>Features that need a newer agent are off in these igloos</span>}
                  </div>
                </li>
              ))}
            </ul>
          )}
        </>
      )}
    </section>
  )
}

function Rollout({ rollout: r, busy, act }: { rollout: AgentRollout; busy: boolean; act: (path: string, what: string, body?: object) => void }) {
  const state = agentRolloutState(r)
  return (
    <li className="rows__split">
      <div className="rows__grow">
        <div className="rows__title">
          <span>{r.version}</span>
          <StatusBadge tone={state.tone}>{state.label}</StatusBadge>
        </div>
        <div className="rows__meta">
          {!r.completed_at && <span>{agentStage(r.stage)}</span>}
          <span>{igloos(r.updated)} updated</span>
          <span>{r.failed} failed</span>
          {r.waiting > 0 && <span>{r.waiting} not answered yet</span>}
        </div>
        <div className="rows__meta">
          <span>
            Started {when(r.started_at)}
            {r.started_by && ` by ${r.started_by}`}
          </span>
          {r.next_stage_at && <span>Next stage {when(r.next_stage_at)} at the earliest</span>}
          {r.completed_at && <span>A newer agent took over {when(r.completed_at)}</span>}
        </div>
        {!r.completed_at && r.paused_reason && <div className="rows__meta">{r.paused_reason}</div>}
      </div>
      {!r.completed_at && (
        <div className="page__actions">
          {r.paused_reason ? (
            <Button
              variant="secondary"
              loading={busy}
              aria-label={`Resume the rollout of ${r.version}`}
              onClick={() => act(`/${encodeURIComponent(r.version)}/resume`, 'resume')}
              data-tour="upgrades-agent-resume"
            >
              Resume
            </Button>
          ) : (
            <Button
              variant="secondary"
              loading={busy}
              aria-label={`Pause the rollout of ${r.version}`}
              onClick={() => act(`/${encodeURIComponent(r.version)}/pause`, 'pause', {})}
              data-tour="upgrades-agent-pause"
            >
              Pause
            </Button>
          )}
        </div>
      )}
    </li>
  )
}
