import { useState } from 'react'
import { Link, useOutletContext } from 'react-router'
import { ApiError, getJSON, sendJSON, type ImportResult, type ImportValidation, type Me } from '../api/client'
import { Button, ErrorState, Skeleton, StatusBadge } from '../components'
import { ImportReview } from './ConfigTransfer'
import { demoSource, nextStep, setupWords, stateWords, type SetupState, type SetupStep } from './setupView'
import { StepUp } from './StepUp'
import { useLoad } from './useLoad'
import './setup.css'

/**
 * Admin → Setup (spec §29.3): the first-run wizard. Eight steps, resumable;
 * each can be skipped but stays flagged until done. Iglu marks what it can
 * check itself; a person confirms the rest.
 */
export function SetupWizard() {
  const me = useOutletContext<Me>()
  const loaded = useLoad(() => getJSON<SetupState>('/api/admin/setup'))
  const [state, setState] = useState<SetupState>()
  const [error, setError] = useState('')
  const [askSignIn, setAskSignIn] = useState(false)
  const current = state ?? (loaded.status === 'ready' ? loaded.data : undefined)
  const act = (p: Promise<SetupState>) => {
    setError('')
    p.then(setState, (e: unknown) => {
      if (e instanceof ApiError && e.code === 'step_up_required') return setAskSignIn(true)
      setError(e instanceof ApiError ? e.message : 'Iglu could not save that.')
    })
  }
  const mark = (step: SetupStep, to: 'done' | 'skipped' | 'todo') => act(sendJSON<SetupState>('PUT', `/api/admin/setup/steps/${step.id}`, { state: to }))
  return (
    <main className="page setup">
      <h1>Set up Iglu</h1>
      <p className="page__hint">
        Work through these once, on a fresh install. Come back at any time: Iglu keeps your place. A skipped step stays flagged until it is done.
      </p>
      {loaded.status === 'loading' && !current && <Skeleton label="Loading setup" lines={8} />}
      {loaded.status === 'error' && !current && (
        <ErrorState title="Unable to load setup" onRetry={loaded.retry}>
          {loaded.error.status === 403 ? 'Setup needs the settings.manage permission.' : 'Iglu could not be reached.'}
        </ErrorState>
      )}
      {current && (
        <>
          <p className="setup__progress" role="status" data-tour="setup-progress">
            <progress max={current.total} value={current.done} aria-label="Setup progress" /> {current.finished ? 'Setup is done.' : setupWords(current)}
          </p>
          {error && (
            <p className="notice notice--error" role="alert">
              {error}
            </p>
          )}
          <ol className="setup__steps">
            {current.steps.map((s, i) => (
              <Step
                key={s.id}
                step={s}
                n={i + 1}
                next={nextStep(current)?.id === s.id}
                me={me}
                onMark={(to) => mark(s, to)}
                onTest={() => act(sendJSON<SetupState>('POST', '/api/admin/setup/web-zone-test'))}
                onImported={() => act(getJSON<SetupState>('/api/admin/setup'))}
              />
            ))}
          </ol>
          {me.permissions.includes('catalog.data.manage') && <DemoData me={me} />}
        </>
      )}
      <StepUp open={askSignIn} onClose={() => setAskSignIn(false)} />
    </main>
  )
}

function Step({ step: s, n, next, me, onMark, onTest, onImported }: {
  step: SetupStep
  n: number
  next: boolean
  me: Me
  onMark: (to: 'done' | 'skipped' | 'todo') => void
  onTest: () => void
  onImported: () => void
}) {
  const words = stateWords[s.state]
  return (
    <li className={`setup__step setup__step--${s.state}${next ? ' setup__step--next' : ''}`} aria-labelledby={`setup-${s.id}`} data-tour={`setup-step-${s.id}`}>
      <div className="setup__head">
        <h2 id={`setup-${s.id}`}>
          <span className="setup__n">{n}.</span> {s.title}
        </h2>
        <StatusBadge tone={words.tone}>{words.word}</StatusBadge>
      </div>
      <p className="setup__detail">{s.detail}</p>
      {s.test && s.id === 'web_zone' && (
        <p className={`notice${s.test.ok ? '' : ' notice--error'}`} role="status">
          Last test: {s.test.message}
        </p>
      )}
      <div className="page__actions setup__actions">
        {s.href && (
          <Link to={s.href} className="btn btn--secondary">
            Open
          </Link>
        )}
        {s.id === 'web_zone' && <Button onClick={onTest}>Test DNS and TLS</Button>}
        {s.id === 'configuration' && s.state !== 'done' && me.permissions.includes('config.import') && <Starter onImported={onImported} />}
        {!s.automatic && s.state !== 'done' && (
          <Button variant="primary" onClick={() => onMark('done')}>
            Mark done
          </Button>
        )}
        {s.state === 'todo' && (
          <Button variant="ghost" onClick={() => onMark('skipped')}>
            Skip for now
          </Button>
        )}
        {(s.state === 'skipped' || (!s.automatic && s.state === 'done')) && (
          <Button variant="ghost" onClick={() => onMark('todo')}>
            Reopen
          </Button>
        )}
      </div>
    </li>
  )
}

/** The starter set, checked and imported like any bundle. */
function Starter({ onImported }: { onImported: () => void }) {
  const [validation, setValidation] = useState<ImportValidation>()
  const [error, setError] = useState('')
  const [done, setDone] = useState<ImportResult>()
  if (done) return <p role="status">The starter set is imported.</p>
  return (
    <div className="setup__starter">
      {!validation && (
        <Button
          onClick={() =>
            sendJSON<ImportValidation>('POST', '/api/admin/setup/starter-set').then(setValidation, (e: unknown) =>
              setError(e instanceof ApiError ? e.message : 'Iglu could not build the starter set.'),
            )
          }
        >
          Use the starter set
        </Button>
      )}
      {validation && (
        <>
          <p className="settings__help">
            “Developers” and “Analysts” groups owned by you, each with a starter policy to change later. Everyone keeps no access until a policy grants it.
          </p>
          <ImportReview
            validation={validation}
            onDone={(r) => {
              setDone(r)
              onImported()
            }}
          />
        </>
      )}
      {error && (
        <p className="notice notice--error" role="alert">
          {error}
        </p>
      )}
    </div>
  )
}

/** The demo database tutorials use (spec §29.3), with the admin as its owner. */
function DemoData({ me }: { me: Me }) {
  const have = useLoad(() =>
    getJSON('/api/admin/data-sources/demo-market-data').then(
      () => true,
      (e: unknown) => (e instanceof ApiError && e.status === 404 ? false : Promise.reject(e)),
    ),
  )
  const [state, setState] = useState<'idle' | 'busy' | 'done' | 'proposed'>('idle')
  const [error, setError] = useState('')
  if (have.status !== 'ready') return null
  const register = () => {
    setState('busy')
    setError('')
    sendJSON('POST', '/api/admin/data-sources', { ...demoSource, owners: [me.id] }).then(
      () => setState('done'),
      (e: unknown) => {
        if (e instanceof ApiError && e.code === 'change_proposed') return setState('proposed')
        setState('idle')
        setError(e instanceof ApiError ? e.message : 'Iglu could not register it.')
      },
    )
  }
  return (
    <section className="setup__extra" aria-labelledby="setup-demo" data-tour="setup-demo-data">
      <h2 id="setup-demo">Demo data for tutorials</h2>
      {have.data || state === 'done' ? (
        <p>The demo market-data database is registered. Practice igloos read it.</p>
      ) : state === 'proposed' ? (
        <p role="status">Sent for approval. It is registered when a second person approves it.</p>
      ) : (
        <>
          <p className="settings__help">
            Tutorials query a small database of made-up prices and trades from practice igloos. Register it, with you as its owner, once the demo-market-data
            container is running.
          </p>
          <Button onClick={register} disabled={state === 'busy'}>
            Register the demo database
          </Button>
        </>
      )}
      {error && (
        <p className="notice notice--error" role="alert">
          {error}
        </p>
      )}
    </section>
  )
}
