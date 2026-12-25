import { useEffect, useRef, useState } from 'react'
import { Link, useLocation } from 'react-router'
import { ApiError, getJSON, sendJSON, type AssistantRight, type ConnectRequest } from '../api/client'
import { Button, ButtonLink, ErrorState, Icon, Skeleton } from '../components'
import { AssistantRights } from './AssistantRights'
import { answersTo, assistantName, givenRights, levelText } from './assistantView'
import './shell.css'
import { useLoad } from './useLoad'

/**
 * Where a person connects an AI assistant (extension spec §51.1): what asks,
 * where the answer goes and what it may do, before anything is given. The
 * assistant opens this page as OAuth's authorization endpoint.
 */
export function Connect() {
  const { search } = useLocation()
  const loaded = useLoad(() => getJSON<ConnectRequest>(`/api/oauth/connect${search}`))
  // The Shell sends a signed-out person to sign in, and brings them back.
  if (loaded.status === 'error' && loaded.error.status === 401) return null
  return (
    <main className="page">
      <h1>Connect an AI assistant</h1>
      {loaded.status === 'loading' && <Skeleton label="Looking up the assistant" lines={4} />}
      {loaded.status === 'error' &&
        (loaded.error.status === 0 || loaded.error.status >= 500 ? (
          <ErrorState title="Can’t look up the assistant" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        ) : (
          <section aria-label="The request" data-tour="connect-problem">
            <p className="notice notice--error" role="alert">
              {loaded.error.detail || 'Iglu can’t read this request.'} Nothing was connected.
            </p>
            <p>
              To start again, connect Iglu in your assistant. <Link to="/profile">Your profile</Link> has the address and the steps.
            </p>
          </section>
        ))}
      {loaded.status === 'ready' && <Request request={loaded.data} query={search} />}
    </main>
  )
}

type Decision = 'connect' | 'refuse'

function Request({ request, query }: { request: ConnectRequest; query: string }) {
  const [unticked, setUnticked] = useState<AssistantRight[]>([])
  const [working, setWorking] = useState<Decision>()
  const [decided, setDecided] = useState<{ what: Decision; location: string }>()
  const [failed, setFailed] = useState('')
  // The buttons go once it is decided, so focus moves to what happened.
  const result = useRef<HTMLParagraphElement>(null)
  useEffect(() => {
    if (!decided) return
    result.current?.focus()
    location.assign(decided.location)
  }, [decided])
  const name = assistantName({ machine: request.name })
  const off = request.mcp === 'off'

  const decide = (what: Decision) => {
    setWorking(what)
    setFailed('')
    const approve = what === 'connect'
    sendJSON<{ location: string }>('POST', '/api/oauth/connect', {
      ...Object.fromEntries(new URLSearchParams(query)),
      approve,
      rights: approve ? givenRights(request.rights, unticked) : [],
    }).then(
      (answer) => setDecided({ what, location: answer.location }),
      (e: unknown) => {
        setWorking(undefined)
        setFailed((e instanceof ApiError && e.detail) || 'Unable to reach Iglu. Check your connection and try again.')
      },
    )
  }

  if (decided)
    return (
      <section aria-label="What happened">
        <p className="notice" role="status" tabIndex={-1} ref={result}>
          {decided.what === 'connect'
            ? `${name} is connected. Go back to it; you can close this page. Disconnect it at any time on your profile.`
            : `Refused. ${name} can’t use Iglu.`}
        </p>
        <div className="page__actions">
          <ButtonLink href={decided.location} data-tour="connect-back">
            Back to the assistant
          </ButtonLink>
        </div>
      </section>
    )
  return (
    <section aria-labelledby="connect-heading" data-tour="connect-request">
      <h2 id="connect-heading">{name} asks to use Iglu as you</h2>
      {off ? (
        <p className="notice" data-tour="connect-off">
          <Icon name="lock" /> {levelText.off} An admin can allow it with the policy setting Iglu for AI assistants.
        </p>
      ) : (
        <p className="device__warn">
          <Icon name="alert" />
          <span>Connect only if you just started this yourself, in an assistant you trust. The name is the assistant’s own word: Iglu can’t check it.</span>
        </p>
      )}
      <dl className="facts">
        <dt>Assistant</dt>
        <dd>{name}</dd>
        <dt>Answer goes to</dt>
        <dd>
          {answersTo(request)} <span className="rows__wrap page__hint">{request.redirect_uri}</span>
        </dd>
      </dl>
      {!off && (
        <>
          <AssistantRights offered={request.rights} level={request.mcp} unticked={unticked} onChange={setUnticked} disabled={!!working} />
          <p className="page__hint">
            What it reads, such as names, files and the output of commands, goes to the AI service it uses. The connection ends after 30 days, or when you disconnect it on your profile.
          </p>
        </>
      )}
      {failed && (
        <p className="notice notice--error" role="alert">
          {failed}
        </p>
      )}
      <div className="page__actions">
        {!off && (
          <Button variant="primary" onClick={() => decide('connect')} loading={working === 'connect'} disabled={working === 'refuse'} data-tour="connect-approve">
            Connect
          </Button>
        )}
        <Button onClick={() => decide('refuse')} loading={working === 'refuse'} disabled={working === 'connect'} data-tour="connect-refuse">
          {off ? 'Back to the assistant' : 'Refuse'}
        </Button>
      </div>
    </section>
  )
}
