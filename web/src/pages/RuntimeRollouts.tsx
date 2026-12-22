import { useState } from 'react'
import { ApiError, getJSON, sendJSON, type RuntimeRollout } from '../api/client'
import { Button, EmptyState, ErrorState, Skeleton, StatusBadge } from '../components'
import { langName, rolloutState, stageLabel } from './runtimeView'
import { useLoad } from './useLoad'
import { dateFormat } from '../time'

const when = dateFormat({ dateStyle: 'medium', timeStyle: 'short' }).format
const plural = new Intl.PluralRules('en')
const counted = (n: number, one: string, other: string) => `${n} ${plural.select(n) === 'one' ? one : other}`

/**
 * Admin → Runtimes → Patch rollouts (spec §12.22): each newly published
 * patch reaches 5%, then 25%, then all igloos on its release line, and
 * pauses above 2% failures. Admins pause and resume them.
 */
export function RuntimeRollouts({ canManage, onStepUp }: { canManage: boolean; onStepUp: () => void }) {
  const loaded = useLoad(() => getJSON<{ rollouts: RuntimeRollout[] }>('/api/admin/runtimes/rollouts'))
  const [busy, setBusy] = useState<string>()
  const [error, setError] = useState<string>()
  const act = (r: RuntimeRollout, op: 'pause' | 'resume') => {
    const key = `${r.lang} ${r.version}`
    setBusy(key)
    setError(undefined)
    sendJSON('POST', `/api/admin/runtimes/rollouts/${encodeURIComponent(r.lang)}/${encodeURIComponent(r.version)}/${op}`, op === 'pause' ? {} : undefined).then(
      () => {
        setBusy(undefined)
        loaded.retry()
      },
      (e: unknown) => {
        setBusy(undefined)
        const failure = e instanceof ApiError ? e : new ApiError(0)
        if (failure.code === 'step_up_required') onStepUp()
        else setError(failure.detail || `Unable to ${op} the rollout. Check your connection and try again.`)
      },
    )
  }

  return (
    <section className="runtimes__updates" aria-labelledby="runtime-rollouts" data-tour="runtimes-rollouts">
      <h2 id="runtime-rollouts">Patch rollouts</h2>
      <p className="settings__help">
        Publishing a newer patch of a version igloos use rolls it out to igloos whose policy has automatic patching: 5%, then 25%, then all of them, a stage at a time
        (runtimes.rollout_stage_hours). A rollout pauses on its own when more than 2% of the igloos it reached failed.
      </p>
      {error && (
        <p className="notice notice--error" role="alert">
          {error}
        </p>
      )}
      {loaded.status === 'loading' && <Skeleton label="Loading patch rollouts" lines={2} />}
      {loaded.status === 'error' && (
        <ErrorState title="Unable to load patch rollouts" onRetry={loaded.retry}>
          Check your connection and try again.
        </ErrorState>
      )}
      {loaded.status === 'ready' &&
        (loaded.data.rollouts.length === 0 ? (
          <EmptyState title="No patch rollouts yet">One starts when a newer patch of a published version is published.</EmptyState>
        ) : (
          <ul className="rows" aria-label="Patch rollouts">
            {loaded.data.rollouts.map((r) => {
              const state = rolloutState(r)
              const name = `${langName(r.lang)} ${r.version}`
              return (
                <li key={`${r.lang} ${r.version}`} className="templates__version">
                  <div className="rows__title">
                    <strong>{name}</strong>
                    <StatusBadge tone={state.tone}>{state.label}</StatusBadge>
                  </div>
                  <div className="rows__meta">
                    {!r.completed_at && <span>{stageLabel(r.stage)}</span>}
                    <span>{`${counted(r.updated, 'igloo', 'igloos')} updated`}</span>
                    <span>{`${r.failed} failed`}</span>
                    <span>Started {when(new Date(r.started_at))}</span>
                    {r.next_stage_at && <span>Next stage {when(new Date(r.next_stage_at))}</span>}
                    {r.completed_at && <span>Replaced by a newer patch {when(new Date(r.completed_at))}</span>}
                  </div>
                  {r.paused_reason && <p className="settings__help">{r.paused_reason}</p>}
                  {canManage && !r.completed_at && (
                    <div className="page__actions">
                      <Button
                        variant="secondary"
                        loading={busy === `${r.lang} ${r.version}`}
                        aria-label={`${r.paused_reason ? 'Resume' : 'Pause'} the rollout of ${name}`}
                        onClick={() => act(r, r.paused_reason ? 'resume' : 'pause')}
                      >
                        {r.paused_reason ? 'Resume' : 'Pause'}
                      </Button>
                    </div>
                  )}
                </li>
              )
            })}
          </ul>
        ))}
    </section>
  )
}
