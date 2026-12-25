import { useState } from 'react'
import { getJSON, type McpCall, type McpLevel } from '../api/client'
import { Button, ErrorState, Skeleton, StatusBadge, Time } from '../components'
import { dateFormat } from '../time'
import { SwitchedOff, useAtHome } from './atHome'
import { callArguments, callResult, levelText, toolTitle } from './assistantView'
import { useLoad } from './useLoad'

const dateTime = dateFormat({ dateStyle: 'medium', timeStyle: 'short' })
const few = 5

/** Profile → Command line: what AI assistants did for the person with iglu mcp (spec §26.4). */
export function AssistantCalls() {
  const atHome = useAtHome()
  const activity = useLoad(() => getJSON<{ mcp: McpLevel; calls: McpCall[] }>('/api/me/mcp-calls'))
  const [all, setAll] = useState(false)
  // The Shell sends a signed-out person to sign in.
  if (activity.status === 'error' && activity.error.status === 401) return null
  const { mcp, calls } = activity.status === 'ready' ? activity.data : { mcp: undefined, calls: [] }
  return (
    <>
      <h3 data-tour="profile-assistants">AI assistants</h3>
      {activity.status === 'loading' && <Skeleton label="Loading what AI assistants did" />}
      {activity.status === 'error' && (
        <ErrorState title="Can’t load what AI assistants did" onRetry={activity.retry}>
          Check your connection and try again.
        </ErrorState>
      )}
      {mcp && (
        <p className="page__hint">
          {mcp === 'off' && atHome ? <SwitchedOff feature="AI assistants" /> : levelText[mcp]}
          {mcp !== 'off' && (
            <>
              {' '}
              To let the assistants on a computer use Iglu, run <code>iglu login --mcp</code> there. What they read goes to the AI service they use.
            </>
          )}
        </p>
      )}
      {mcp && mcp !== 'off' && calls.length === 0 && <p className="notice">No AI assistant used Iglu for you in the last 30 days.</p>}
      {calls.length > 0 && (
        <ul className="rows" aria-label="What AI assistants did in the last 30 days">
          {calls.slice(0, all ? undefined : few).map((c, i) => {
            const result = callResult(c)
            return (
              <li key={i}>
                <div className="rows__title">
                  {toolTitle(c.tool)} <StatusBadge tone={result.tone}>{result.text}</StatusBadge>
                </div>
                <div className="rows__meta">
                  <Time at={c.at}>{dateTime.format(new Date(c.at))}</Time>
                  {c.machine && <span className="rows__long">{c.machine}</span>}
                  {callArguments(c.arguments) && <span className="rows__long">{callArguments(c.arguments)}</span>}
                </div>
              </li>
            )
          })}
        </ul>
      )}
      {!all && calls.length > few && (
        <div>
          <Button onClick={() => setAll(true)} data-tour="assistant-calls-all">
            Show all {calls.length}
          </Button>
        </div>
      )}
    </>
  )
}
