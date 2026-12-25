import { useEffect, useRef, useState, type ReactNode } from 'react'
import { ApiError, getJSON } from '../api/client'
import { Button } from '../components'
import { IglooBuild } from './IglooBuild'
import './first-start.css'

type FinishingProps = {
  /** Where Iglu answers, once it took what it was sent. */
  address?: string
  /** What it was sent is a backup, not answers. */
  restoring?: boolean
  /** The way on once Iglu is ready: where it leads and what the button says. */
  to?: string
  go: string
  children: ReactNode
}

/** Iglu saves what it was sent and goes on into its normal start; the page waits for it. */
export function Finishing({ address, restoring, to, go, children }: FinishingProps) {
  const [state, setState] = useState<'starting' | 'ready' | 'slow'>('starting')
  useEffect(() => {
    if (!address || state !== 'starting') return
    let live = true
    let timer: ReturnType<typeof setTimeout>
    const until = Date.now() + 60_000
    const ask = () =>
      getJSON('/api/me').then(
        () => live && setState('ready'),
        (e: unknown) => {
          if (!live) return
          // Any other answer, such as "sign in first" at a company, is Iglu's own.
          if (e instanceof ApiError && e.status > 0 && e.status !== 502 && e.status !== 503) return setState('ready')
          if (Date.now() > until) return setState('slow')
          timer = setTimeout(ask, 500)
        },
      )
    void ask()
    return () => {
      live = false
      clearTimeout(timer)
    }
  }, [address, state])
  const heading = useRef<HTMLHeadingElement>(null)
  useEffect(() => heading.current?.focus(), [state])
  const words = restoring
    ? { ready: 'Iglu is back', busy: 'Restoring Iglu', sent: 'Putting the backup in place. A large one takes a few minutes.', saved: 'Your backup is in place.' }
    : { ready: 'Iglu is ready', busy: 'Setting up Iglu', sent: 'Checking your answers and saving them.', saved: 'Your answers are saved.' }
  return (
    <Frame>
      <div className="assistant__form">
        <div className="assistant__head assistant__head--middle">
          <IglooBuild step={1} steps={1} lit={state === 'ready'} />
          <h1 ref={heading} tabIndex={-1}>
            {state === 'ready' ? words.ready : state === 'slow' ? 'Iglu is still starting' : words.busy}
          </h1>
          {state === 'ready' ? (
            <p>{children}</p>
          ) : state === 'slow' ? (
            <p>{words.saved} If this lasts, the log of the Iglu server says what holds it up.</p>
          ) : (
            <p role="status">{address ? `${words.saved} Iglu is starting.` : words.sent}</p>
          )}
          {state === 'starting' && <progress className="assistant__progress" aria-label={words.busy} />}
        </div>
        <footer className="assistant__foot assistant__foot--middle">
          {state === 'ready' && (
            <Button variant="primary" onClick={() => window.location.assign(to ?? '/')} data-tour="set-up-start">
              {go}
            </Button>
          )}
          {state === 'slow' && <Button onClick={() => setState('starting')}>Keep waiting</Button>}
        </footer>
      </div>
    </Frame>
  )
}

/** One window in the middle of the screen, over a snowfield at night. */
export function Frame({ children }: { children: ReactNode }) {
  return (
    <div className="assistant">
      <svg className="assistant__land" viewBox="0 0 1200 240" preserveAspectRatio="none" aria-hidden="true">
        <path d="M0 120Q260 20 560 100T1200 60V240H0z" />
        <path d="M0 190Q340 90 720 170T1200 150V240H0z" />
      </svg>
      <main className="assistant__window">{children}</main>
    </div>
  )
}
