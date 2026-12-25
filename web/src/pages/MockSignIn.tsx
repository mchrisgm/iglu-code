import { useState } from 'react'
import { useSearchParams } from 'react-router'
import { ApiError, getJSON, type MockPerson, type ProviderID } from '../api/client'
import { Checkbox, ErrorState, Skeleton } from '../components'
import { NotFound } from './NotFound'
import { SignInFrame } from './SignIn'
import { useLoad } from './useLoad'

const names: Record<ProviderID, string> = { microsoft: 'Microsoft', github: 'GitHub', oidc: 'OpenID Connect', home: 'Iglu at home' }

/** How the mock OpenID Connect provider can fall short, by the switch the server reads after a person's code. */
const shortcomings = { 'no-refresh': 'Give no refresh token', 'no-auth-time': 'Leave out when they signed in', 'many-groups': 'Send too many groups' }

/**
 * The stand-in for the provider's own sign-in page in mock mode (spec §30):
 * pick a demo person instead of typing a password. Outside mock mode the
 * people list answers 404 and so does this page.
 */
export function MockSignIn() {
  const [params] = useSearchParams()
  const provider = params.get('provider') ?? ''
  const state = params.get('state') ?? ''
  // The mock Azure DevOps push app borrows this picker for its consent page.
  const callback = params.get('consent') === 'ado-push' ? '/auth/ado-push/callback' : `/auth/callback/${provider}`
  const known = Object.hasOwn(names, provider)
  const [switches, setSwitches] = useState<string[]>([])
  const people = useLoad(() =>
    known ? getJSON<{ people: MockPerson[] }>(`/api/mock/people?provider=${provider}`) : Promise.reject(new ApiError(404)),
  )

  if (people.status === 'error' && people.error.status === 404) return <NotFound />
  return (
    <SignInFrame>
      <h1>Choose who to sign in as</h1>
      <p className="text-secondary">Mock {known ? names[provider as ProviderID] : ''} sign-in. Each person shows a different part of Iglu.</p>
      {provider === 'oidc' && (
        <fieldset className="people__switches" data-tour="mock-switches">
          <legend>What the provider does wrong</legend>
          {Object.entries(shortcomings).map(([id, label]) => (
            <Checkbox key={id} label={label} checked={switches.includes(id)} onChange={(e) => setSwitches(e.target.checked ? [...switches, id] : switches.filter((s) => s !== id))} />
          ))}
        </fieldset>
      )}
      {people.status === 'loading' && <Skeleton label="Loading people" lines={6} />}
      {people.status === 'error' && (
        <ErrorState title="Can’t load the people" onRetry={people.retry}>
          Check your connection and try again.
        </ErrorState>
      )}
      {people.status === 'ready' && (
        <ul className="people" data-tour="mock-people">
          {people.data.people.map((p) => (
            <li key={p.code}>
              <a href={`${callback}?code=${encodeURIComponent([p.code, ...switches].join('+'))}&state=${encodeURIComponent(state)}`}>
                <span className="people__name">{p.name}</span>
                <span className="people__login">{p.login}</span>
                <span className="people__note">{p.note}</span>
              </a>
            </li>
          ))}
        </ul>
      )}
    </SignInFrame>
  )
}
