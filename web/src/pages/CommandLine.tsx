import { useEffect, useRef, useState } from 'react'
import { Link } from 'react-router'
import { getJSON, sendJSON, type CliToken } from '../api/client'
import { Button, ErrorState, Skeleton, Time } from '../components'
import { machineName } from './deviceView'
import { useLoad } from './useLoad'
import { dateFormat } from '../time'

// cliapi.DownloadURL on the server.
const download = 'https://github.com/mchrisgm/iglu-code/releases/latest'

const dateTime = dateFormat({ dateStyle: 'medium', timeStyle: 'short' })

/** Profile → Command line (spec §24.7): the computers signed in with the iglu command, each of which can be signed out. */
export function CommandLine() {
  const list = useLoad(() => getJSON<{ tokens: CliToken[] }>('/api/me/cli-tokens'))
  const [ended, setEnded] = useState<string[]>([])
  const [working, setWorking] = useState<string>()
  const [outcome, setOutcome] = useState<{ tone: 'ok' | 'error'; text: string }>()
  const result = useRef<HTMLParagraphElement>(null)
  // The row goes with its button, so focus moves to what happened.
  useEffect(() => {
    if (outcome?.tone === 'ok') result.current?.focus()
  }, [outcome])

  const signOut = (t: CliToken) => {
    setWorking(t.id)
    setOutcome(undefined)
    sendJSON('DELETE', `/api/me/cli-tokens/${t.id}`).then(
      () => {
        setWorking(undefined)
        setEnded((ids) => [...ids, t.id])
        setOutcome({ tone: 'ok', text: `${machineName(t)} signed out. Its tunnels close within seconds.` })
      },
      () => {
        setWorking(undefined)
        setOutcome({ tone: 'error', text: `Unable to sign out ${machineName(t)}. Check your connection and try again.` })
      },
    )
  }

  // The Shell sends a signed-out person to sign in.
  if (list.status === 'error' && list.error.status === 401) return null
  const tokens = list.status === 'ready' ? list.data.tokens.filter((t) => t.kind === 'command' && !ended.includes(t.id)) : []
  return (
    <section aria-labelledby="command-line-heading" data-tour="profile-command-line">
      <h2 id="command-line-heading">Command line</h2>
      <p className="page__hint">
        Computers signed in with the iglu command, which opens your igloos’ ports and sites on your own machine. To add one,{' '}
        <a href={download}>download the command</a>, run <code>iglu login {location.origin}</code> there and <Link to="/device">enter its code</Link>. With <code>iglu login --mcp</code>, AI assistants on that computer can use Iglu through the command.
      </p>
      {outcome && (
        <p className={outcome.tone === 'ok' ? 'notice' : 'notice notice--error'} role={outcome.tone === 'ok' ? 'status' : 'alert'} tabIndex={-1} ref={result}>
          {outcome.text}
        </p>
      )}
      {list.status === 'loading' && <Skeleton label="Loading your computers" />}
      {list.status === 'error' && (
        <ErrorState title="Can’t load your computers" onRetry={list.retry}>
          Check your connection and try again.
        </ErrorState>
      )}
      {list.status === 'ready' && tokens.length === 0 && <p className="notice">No computer is signed in with the iglu command.</p>}
      {tokens.length > 0 && (
        <ul className="rows" aria-label="Signed-in computers">
          {tokens.map((t) => (
            <li key={t.id} className="rows__split">
              <div>
                <div className="rows__title rows__long">{machineName(t)}</div>
                <div className="rows__meta">
                  <span>
                    {t.os}, iglu {t.version}
                  </span>
                  {t.ip && <span>{t.ip}</span>}
                  {t.scopes.includes('mcp') && <span>AI assistants may use Iglu</span>}
                  <span>
                    Signed in <Time at={t.created_at}>{dateTime.format(new Date(t.created_at))}</Time>
                  </span>
                  <span>
                    Last used <Time at={t.last_used_at}>{dateTime.format(new Date(t.last_used_at))}</Time>
                  </span>
                </div>
              </div>
              <Button onClick={() => signOut(t)} loading={working === t.id} aria-label={`Sign out ${machineName(t)}`} data-tour="cli-sign-out">
                Sign out
              </Button>
            </li>
          ))}
        </ul>
      )}
    </section>
  )
}
