import { useState, type ReactNode } from 'react'
import { Navigate, useSearchParams } from 'react-router'
import { ApiError, getJSON, sendJSON, type AuthProviders } from '../api/client'
import { Button, ButtonLink, EmptyState, ErrorState, Icon, Logo, Skeleton, TextField } from '../components'
import { InsecureBar } from './InsecureBar'
import './sign-in.css'
import { signInErrorMessage, signInReference } from './signInErrors'
import { useLoad } from './useLoad'

/** The frame shared by the sign-in page and the mock person picker. */
export function SignInFrame({ children }: { children: ReactNode }) {
  return (
    <div className="signin">
      <aside className="signin__brand">
        <Logo size={56} />
        <p className="signin__name">Iglu</p>
        <p className="signin__tagline">Your workspace, ready when you are.</p>
      </aside>
      <main className="signin__main">{children}</main>
    </div>
  )
}

export function SignIn() {
  const [params] = useSearchParams()
  const code = params.get('error')
  const providers = useLoad(() => getJSON<AuthProviders>('/auth/providers'))
  const firm = providers.status === 'ready' ? providers.data.providers.find((p) => p.id === 'oidc')?.name : undefined
  const error = signInErrorMessage(code, params.get('provider') === 'oidc' || code === 'provider_down' ? firm : undefined)
  const reference = signInReference(params.get('ref'))

  if (providers.status === 'error' && providers.error.code === 'not_set_up') return <Navigate to="/set-up" replace />
  if (providers.status === 'ready' && providers.data.home) return <Passcode />
  return (
    <SignInFrame>
      {providers.status === 'ready' && providers.data.insecure_dev && <InsecureBar />}
      <h1>Sign in to Iglu</h1>
      {error && (
        <p className="signin__error" role="alert">
          <Icon name="alert" />
          <span>
            {error}
            {reference && (
              <span className="signin__reference">
                Reference for IT: <code>{reference}</code>
              </span>
            )}
            {code === 'not_fresh' && (
              <a className="signin__reference" href="/">
                Back to Iglu
              </a>
            )}
          </span>
        </p>
      )}
      {!error && params.get('notice') === 'company' && providers.status === 'ready' && providers.data.providers[0] && (
        <p className="notice" role="status">
          The company sign-in has changed. To work as an admin, sign in with {providers.data.providers[0].name}.
        </p>
      )}
      {providers.status === 'loading' && <Skeleton label="Loading sign-in options" lines={2} />}
      {providers.status === 'error' && (
        <ErrorState title="Can’t reach Iglu" onRetry={providers.retry}>
          Check your connection and try again.
        </ErrorState>
      )}
      {providers.status === 'ready' && providers.data.providers.length === 0 && (
        <EmptyState title="Sign-in isn’t set up yet">An administrator needs to turn on Microsoft, GitHub or OpenID Connect sign-in.</EmptyState>
      )}
      {providers.status === 'ready' && providers.data.providers.length > 0 && (
        <>
          <p className="text-secondary">Use your work account.</p>
          <div className="signin__providers">
            {providers.data.providers.map((p, i) => (
              <ButtonLink key={p.id} variant={i === 0 ? 'primary' : 'secondary'} href={`/auth/login/${p.id}`} data-tour={`sign-in-${p.id}`}>
                Sign in with {p.name}
              </ButtonLink>
            ))}
          </div>
          {providers.data.mock && <p className="signin__mock">Mock mode. Sign-in is simulated and no real account is used.</p>}
        </>
      )}
    </SignInFrame>
  )
}

/** What a new device sees at home (home spec §44.2): the passcode once, and it is remembered. */
function Passcode() {
  const [passcode, setPasscode] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const enter = () => {
    if (!passcode) return setError('Enter your passcode.')
    setBusy(true)
    setError('')
    sendJSON<{ location: string }>('POST', '/auth/passcode', { passcode }).then(
      ({ location }) => window.location.assign(location),
      (e: unknown) => {
        setBusy(false)
        setPasscode('')
        setError(e instanceof ApiError && e.detail ? e.detail : 'Iglu did not answer. Check your connection and try again.')
      },
    )
  }
  return (
    <SignInFrame>
      <h1>Enter your passcode</h1>
      <p className="text-secondary">This device is new here. It is asked once, and then remembered.</p>
      <form
        className="signin__form"
        noValidate
        onSubmit={(e) => {
          e.preventDefault()
          enter()
        }}
      >
        <TextField
          label="Passcode"
          type="password"
          autoComplete="current-password"
          autoFocus
          value={passcode}
          error={error}
          onChange={(e) => {
            setError('')
            setPasscode(e.target.value)
          }}
          maxLength={200}
          data-tour="passcode"
        />
        <div>
          <Button type="submit" variant="primary" loading={busy} data-tour="passcode-enter">
            Open Iglu
          </Button>
        </div>
      </form>
      <details className="signin__mock">
        <summary>Forgot your passcode?</summary>
        <p>
          Set a new one on the server with <code>iglu-admin home passcode</code>.
        </p>
      </details>
    </SignInFrame>
  )
}
