import { useState } from 'react'
import { ApiError, sendJSON } from '../api/client'
import { Button, ErrorState, Skeleton, StatusBadge } from '../components'
import { line } from './hostingView'
import { RunLog } from './RunLog'
import { durationText } from './liveView'
import { setupText, settingUp, stepState, type IglooSetup, type SetupStep } from './repoSetupView'
import { useWatched, type Watched } from './useWatched'
import './setup-panel.css'

/** An igloo's setup from its repository's file, looked at often while a step runs. Nothing is asked for an igloo without one. */
export const useSetup = (iglooId: string, has: boolean) => useWatched<IglooSetup>(has ? `/api/igloos/${iglooId}/setup` : undefined, (s) => (settingUp(s) ? 2000 : 30_000))

type Props = { iglooId: string; owner: boolean; running: boolean; setup: Watched<IglooSetup>; onRetried?: () => void }

/** The setup steps a repository's file declares (spec §11.1): how each went, what it printed, and running them again. */
export function SetupPanel({ iglooId, owner, running, setup: { data, error, reload }, onRetried }: Props) {
  const [sending, setSending] = useState(false)
  const [problem, setProblem] = useState('')
  if (!data)
    return error ? (
      <ErrorState title="Unable to load the setup" onRetry={reload}>
        Check your connection and try again.
      </ErrorState>
    ) : (
      <Skeleton label="Loading the setup" lines={3} />
    )
  if (data.steps.length === 0) return null
  const retry = () => {
    setSending(true)
    setProblem('')
    sendJSON<IglooSetup>('POST', `/api/igloos/${iglooId}/setup/retry`).then(
      () => {
        setSending(false)
        reload()
        onRetried?.()
      },
      (e: unknown) => {
        setSending(false)
        setProblem((e instanceof ApiError && e.detail) || 'Unable to run the setup again. Check your connection and try again.')
      },
    )
  }
  return (
    <details className="setup-panel" open={data.state !== 'done'} data-tour="igloo-setup">
      <summary>
        <h2>Setup</h2>
        <span role="status">{setupText(data, running)}</span>
      </summary>
      <p className="igloo-page__muted">
        Steps from <code>{data.file}</code> in {data.repo}, run in <code>{data.dir}</code>.
      </p>
      <ol className="setup-panel__steps">
        {data.steps.map((s, i) => (
          // The output viewer starts again when a step ends or runs again.
          <Step key={`${i} ${s.state} ${s.started_at}`} step={s} log={owner && s.has_log ? `/api/igloos/${iglooId}/setup/steps/${i}/log` : undefined} running={running} />
        ))}
      </ol>
      {problem && (
        <p className="notice notice--error" role="alert">
          {problem}
        </p>
      )}
      {owner && !settingUp(data) && (
        <div>
          <Button variant={data.state === 'failed' ? 'primary' : undefined} loading={sending} onClick={retry} data-tour="igloo-setup-retry">
            {data.state === 'failed' ? 'Retry setup' : 'Run setup again'}
          </Button>
        </div>
      )}
    </details>
  )
}

function Step({ step: s, log, running }: { step: SetupStep; log?: string; running: boolean }) {
  const live = s.state === 'running'
  const [open, setOpen] = useState(live || s.state === 'failed' || s.state === 'timed_out')
  const { label, tone } = stepState(s.state)
  const took = s.started_at && s.ended_at ? durationText((Date.parse(s.ended_at) - Date.parse(s.started_at)) / 1000) : ''
  return (
    <li>
      <div className="setup-panel__step">
        <div className="setup-panel__what">
          <strong>{s.name}</strong>
          <code>{line(s.run)}</code>
        </div>
        <StatusBadge tone={tone}>{label}</StatusBadge>
        {took && <span className="setup-panel__took">{took}</span>}
        {log && (
          <Button variant="ghost" aria-expanded={open} onClick={() => setOpen(!open)}>
            {open ? 'Hide output' : 'Output'}
            <span className="visually-hidden"> of {s.name}</span>
          </Button>
        )}
      </div>
      {s.reason && <p className="setup-panel__reason">{s.reason}</p>}
      {open && log && <RunLog path={log} live={live} running={running} />}
    </li>
  )
}
