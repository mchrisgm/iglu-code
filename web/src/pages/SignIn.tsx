import type { ReactNode } from 'react'
import { useSearchParams } from 'react-router'
import { getJSON, type AuthProviders } from '../api/client'
import { ButtonLink, EmptyState, ErrorState, Icon, Logo, Skeleton } from '../components'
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
