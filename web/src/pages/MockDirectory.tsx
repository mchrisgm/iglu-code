import { useState } from 'react'
import { ApiError, getJSON, sendJSON, type MockPerson } from '../api/client'
import type { operations } from '../api/schema'
import { Button, ErrorState, Skeleton, TextField } from '../components'
import { NotFound } from './NotFound'
import { counted } from './SettingsEdit'
import './shell.css'
import { useLoad } from './useLoad'

type Do = operations['changeMockDirectory']['requestBody']['content']['application/json']['do']

const changes: { id: Do; button: string; what: string }[] = [
  { id: 'load', button: 'Send everybody', what: 'Everybody in the firm but Sam Singh, and the groups they are in. Sending again puts back what the changes below did.' },
  { id: 'joiner', button: 'Somebody joins', what: 'Sam Singh starts as an analyst.' },
  { id: 'mover', button: 'Somebody moves', what: 'Dave Diaz moves to research, with another title, cost centre and group.' },
  { id: 'leaver', button: 'Somebody leaves', what: 'Wes Wong is no longer active. Iglu signs Wes out and stops their igloos and jobs. Sending everybody again lets Wes back in.' },
  { id: 'rename', button: 'A group gets another name', what: 'Analysts becomes Research analysts. What the group gives in Iglu stays.' },
]

/**
 * The stand-in for the firm's identity provider in mock mode, which pushes its
 * directory over SCIM with a token that an admin made (extension spec §41.1).
 * Outside mock mode the list of people answers 404, and so does this page.
 */
export function MockDirectory() {
  const mock = useLoad(() => getJSON<{ people: MockPerson[] }>('/api/mock/people?provider=oidc'))
  const [token, setToken] = useState('')
  const [asked, setAsked] = useState(false)
  const [sending, setSending] = useState<Do>()
  const [notice, setNotice] = useState<{ text: string; error?: boolean }>()
  if (mock.status === 'error' && mock.error.status === 404) return <NotFound />
  const send = (what: Do) => {
    setAsked(true)
    setNotice(undefined)
    if (!token.trim()) return
    setSending(what)
    sendJSON<{ requests: number }>('POST', '/api/mock/scim', { do: what, token: token.trim() })
      .then(
        ({ requests }) => setNotice({ text: `Sent. It took ${counted(requests, 'request', 'requests')}, and Iglu took them all.` }),
        (e: unknown) => setNotice({ error: true, text: (e instanceof ApiError && e.detail) || 'Unable to send. Check your connection and try again.' }),
      )
      .finally(() => setSending(undefined))
  }
  return (
    <main className="page">
      <h1>Simulated identity provider</h1>
      <p className="page__hint">In demo mode this page stands in for the provider’s own admin pages. It sends the firm’s directory to Iglu over SCIM, as a real provider would.</p>
      {mock.status === 'loading' && <Skeleton label="Loading the simulated provider" lines={6} />}
      {mock.status === 'error' && (
        <ErrorState title="Unable to load the simulated provider" onRetry={mock.retry}>
          Check your connection and try again.
        </ErrorState>
      )}
      {mock.status === 'ready' && (
        <>
          <TextField
            label="SCIM token"
            type="password"
            value={token}
            onChange={(e) => setToken(e.target.value)}
            maxLength={200}
            autoComplete="off"
            spellCheck={false}
            help="Made in Iglu, under Settings, Identity & sessions."
            error={asked && !token.trim() ? 'Paste the token first.' : undefined}
            data-tour="mock-scim-token"
          />
          {notice && (
            <p className={`notice${notice.error ? ' notice--error' : ''}`} role={notice.error ? 'alert' : 'status'}>
              {notice.text}
            </p>
          )}
          <ul className="rows" aria-label="What to send">
            {changes.map((c) => (
              <li key={c.id} className="rows__split">
                <span className="rows__grow">{c.what}</span>
                <Button onClick={() => send(c.id)} loading={sending === c.id} disabled={!!sending} data-tour={`mock-scim-${c.id}`}>
                  {c.button}
                </Button>
              </li>
            ))}
          </ul>
        </>
      )}
    </main>
  )
}
