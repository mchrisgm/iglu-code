import { useState } from 'react'
import type { McpCall } from '../api/client'
import { Button, StatusBadge, Time } from '../components'
import { dateFormat } from '../time'
import { callArguments, callResult, callTitle } from './assistantView'

const dateTime = dateFormat({ dateStyle: 'medium', timeStyle: 'short' })
const few = 5

/** Profile → AI assistants: what they did for the person (spec §26.4). */
export function AssistantCalls({ calls }: { calls: McpCall[] }) {
  const [all, setAll] = useState(false)
  return (
    <>
      <h3 data-tour="assistant-calls">What they did</h3>
      {calls.length === 0 && <p className="notice">No AI assistant used Iglu for you in the last 30 days.</p>}
      {calls.length > 0 && (
        <ul className="rows" aria-label="What AI assistants did in the last 30 days">
          {calls.slice(0, all ? undefined : few).map((c, i) => {
            const result = callResult(c)
            return (
              <li key={i}>
                <div className="rows__title">
                  {callTitle(c)} <StatusBadge tone={result.tone}>{result.text}</StatusBadge>
                </div>
                <div className="rows__meta">
                  <Time at={c.at}>{dateTime.format(new Date(c.at))}</Time>
                  {c.machine && <span className="rows__long">{c.machine}</span>}
                  {callArguments(c) && <span className="rows__long">{callArguments(c)}</span>}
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
