import { useEffect, useRef, useState, type FormEvent } from 'react'
import { useSearchParams } from 'react-router'
import { getJSON, post, type DeviceRequest } from '../api/client'
import { Button, ErrorState, Icon, Skeleton, TextField, Time } from '../components'
import { codeProblem, machineName, scopeWords, shownCode } from './deviceView'
import './shell.css'
import { useLoad } from './useLoad'
import { dateFormat } from '../time'

const timeOnly = dateFormat({ timeStyle: 'short' })

/**
 * Where a person approves a sign-in of the iglu command (spec §24.7): what
 * asks, from where and for what, before anything is given. The command opens
 * this page with its code; someone without a browser there types the code.
 */
export function Device() {
  const [params, setParams] = useSearchParams()
  const code = shownCode(params.get('code') ?? '')
  return (
    <main className="page">
      <h1>Sign in the iglu command</h1>
      {code ? <Request key={code} code={code} onOther={() => setParams({})} /> : <EnterCode onCode={(c) => setParams({ code: c })} />}
    </main>
  )
}

function EnterCode({ onCode }: { onCode: (code: string) => void }) {
  const [typed, setTyped] = useState('')
  const [problem, setProblem] = useState('')
  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (typed.length === 9) onCode(typed)
    else setProblem('Enter all 8 letters your terminal shows.')
  }
  return (
    <section aria-label="Enter the code" data-tour="device-enter">
      <p>Type the code your terminal shows after you run iglu login.</p>
      <form className="device__form" onSubmit={submit} noValidate>
        <TextField
          label="Code"
          placeholder="BCDF-GHJK"
          autoComplete="off"
          autoCapitalize="characters"
          spellCheck={false}
          value={typed}
          error={problem}
          onChange={(e) => {
            setTyped(shownCode(e.target.value))
            setProblem('')
          }}
          data-tour="device-code"
        />
        <div>
          <Button type="submit" variant="primary" data-tour="device-continue">
            Continue
          </Button>
        </div>
      </form>
    </section>
  )
}

type Decision = 'approve' | 'deny'

function Request({ code, onOther }: { code: string; onOther: () => void }) {
  const loaded = useLoad(() => getJSON<DeviceRequest>(`/api/device/requests/${encodeURIComponent(code)}`))
  const [working, setWorking] = useState<Decision>()
  const [decided, setDecided] = useState<Decision>()
  const [failed, setFailed] = useState('')
  // The buttons go once it is decided, so focus moves to what happened.
  const result = useRef<HTMLParagraphElement>(null)
  useEffect(() => {
    if (decided) result.current?.focus()
  }, [decided])

  const decide = (decision: Decision) => {
    setWorking(decision)
    setFailed('')
    post(`/api/device/requests/${encodeURIComponent(code)}/${decision}`).then(
      () => setDecided(decision),
      (error: unknown) => {
        setWorking(undefined)
        setFailed(codeProblem(error))
      },
    )
  }

  if (loaded.status === 'loading') return <Skeleton label="Looking up the code" lines={4} />
  if (loaded.status === 'error') {
    // The Shell sends a signed-out person to sign in.
    if (loaded.error.status === 401) return null
    return (
      <section aria-label="The code">
        <ErrorState title={`Can’t open code ${code}`} onRetry={loaded.retry}>
          {codeProblem(loaded.error)}
        </ErrorState>
        <div>
          <Button onClick={onOther} data-tour="device-other">
            Enter another code
          </Button>
        </div>
      </section>
    )
  }
  const request = loaded.data
  if (decided)
    return (
      <p className="notice" role="status" tabIndex={-1} ref={result}>
        {decided === 'approve'
          ? `${machineName(request)} is signed in. Go back to your terminal; you can close this page. Sign it out at any time under Command line on your profile.`
          : 'Refused. Nothing was signed in. If you didn’t start this, tell IT that someone sent you a code.'}
      </p>
    )
  return (
    <section aria-labelledby="device-heading" data-tour="device-request">
      <h2 id="device-heading">A computer asks to sign in as you</h2>
      <p className="device__warn">
        <Icon name="alert" />
        <span>
          Approve only if you just ran iglu login yourself and your terminal shows <strong>{code}</strong>. Iglu never sends you a code, and nobody from IT will ask
          you to approve one.
        </span>
      </p>
      <dl className="facts">
        <dt>Code</dt>
        <dd>
          <code>{code}</code>
        </dd>
        <dt>Computer</dt>
        <dd>{machineName(request)}</dd>
        <dt>System</dt>
        <dd>
          {request.os}, iglu {request.version}
        </dd>
        {request.ip && (
          <>
            <dt>Address</dt>
            <dd>{request.ip}</dd>
          </>
        )}
        <dt>Asked</dt>
        <dd>
          <Time at={request.created_at}>{timeOnly.format(new Date(request.created_at))}</Time>, expires{' '}
          <Time at={request.expires_at}>{timeOnly.format(new Date(request.expires_at))}</Time>
        </dd>
      </dl>
      <h3 id="device-scopes">It will be able to</h3>
      <ul className="device__scopes" aria-labelledby="device-scopes">
        {request.scopes.map((s) => (
          <li key={s}>{scopeWords(s)}</li>
        ))}
      </ul>
      <p className="page__hint">It can’t change anything else, and it can’t use your admin rights. The sign-in ends 30 days after its last use.</p>
      {failed && (
        <p className="notice notice--error" role="alert">
          {failed}
        </p>
      )}
      <div className="page__actions">
        <Button variant="primary" onClick={() => decide('approve')} loading={working === 'approve'} disabled={working === 'deny'} data-tour="device-approve">
          Approve sign-in
        </Button>
        <Button onClick={() => decide('deny')} loading={working === 'deny'} disabled={working === 'approve'} data-tour="device-deny">
          Refuse
        </Button>
      </div>
    </section>
  )
}
