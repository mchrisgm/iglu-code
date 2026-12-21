import { useSearchParams } from 'react-router'
import { ApiError, getJSON, type MockPerson, type ProviderID } from '../api/client'
import { ErrorState, Skeleton } from '../components'
import { NotFound } from './NotFound'
import { SignInFrame } from './SignIn'
import { useLoad } from './useLoad'

const names: Record<ProviderID, string> = { microsoft: 'Microsoft', github: 'GitHub' }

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
  const known = provider in names
  const people = useLoad(() =>
    known ? getJSON<{ people: MockPerson[] }>(`/api/mock/people?provider=${provider}`) : Promise.reject(new ApiError(404)),
  )

  if (people.status === 'error' && people.error.status === 404) return <NotFound />
  return (
    <SignInFrame>
      <h1>Choose who to sign in as</h1>
      <p className="text-secondary">Mock {known ? names[provider as ProviderID] : ''} sign-in. Each person shows a different part of Iglu.</p>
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
              <a href={`${callback}?code=${encodeURIComponent(p.code)}&state=${encodeURIComponent(state)}`}>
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
