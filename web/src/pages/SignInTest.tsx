import { Fragment, useState } from 'react'
import { useSearchParams } from 'react-router'
import { ApiError, getJSON, postJSON, type SettingDefinition, type SignInTest } from '../api/client'
import { Button, ErrorState, Skeleton, StatusBadge, Time } from '../components'
import { dateFormat } from '../time'
import { signInFacts, signInWarnings } from './signInTestView'
import { Snippet } from './SshKeys'
import { useLoad } from './useLoad'

const when = dateFormat({ dateStyle: 'medium', timeStyle: 'short' }).format
const at = '/api/admin/sign-in-test'

/**
 * Settings → Identity: what the firm's own OpenID Connect provider needs, and
 * a test that shows what it really sends (extension spec §34.5). The test uses
 * the saved settings and signs nobody in.
 */
export function SignInTestPanel({ canTest, registry, unsaved }: { canTest: boolean; registry: SettingDefinition[]; unsaved: boolean }) {
  const [params] = useSearchParams()
  const [back] = useState(() => params.get('tested') === '1')
  const loaded = useLoad(() => getJSON<SignInTest>(at))
  const [starting, setStarting] = useState(false)
  const [failed, setFailed] = useState('')
  const test = () => {
    setStarting(true)
    setFailed('')
    postJSON<{ location: string }>(at).then(
      ({ location }) => window.location.assign(location),
      (e: unknown) => {
        setStarting(false)
        setFailed((e instanceof ApiError && e.detail) || 'The test did not start. Check your connection and try again.')
      },
    )
  }
  const now = loaded.status === 'ready' ? loaded.data : undefined
  const last = now?.last
  const warnings = last ? signInWarnings(last.found) : []

  return (
    <section className="transfer__part" aria-labelledby="sign-in-test-title" data-tour="sign-in-test">
      <div className="settings__heading">
        <h3 id="sign-in-test-title">OpenID Connect sign-in</h3>
        {now && <StatusBadge tone={now.on ? 'success' : 'neutral'}>{now.on ? 'On' : 'Off'}</StatusBadge>}
      </div>
      {loaded.status === 'loading' && <Skeleton label="Loading the sign-in test" lines={4} />}
      {loaded.status === 'error' && (
        <ErrorState title="Unable to load the sign-in test" onRetry={loaded.retry}>
          {loaded.error.detail || 'Check your connection and try again.'}
        </ErrorState>
      )}
      {now && (
        <>
          <p className="settings__help">
            People can sign in with the firm’s own provider, such as Okta or authentik, once a test has passed with the settings below. Then add oidc to Sign-in providers.
          </p>
          <h4>Callback address to register at the provider</h4>
          <Snippet name="callback address" text={now.callback_url} />
          {now.missing.length > 0 && (
            <div className="notice">
              <p>Still needed before a test:</p>
              <ul>
                {now.missing.map((key) => {
                  const def = registry.find((d) => d.key === key)
                  return (
                    <li key={key}>
                      {def ? (
                        `${def.label}, saved below`
                      ) : (
                        <>
                          The client secret, as <code>{key}</code> where Iglu runs
                        </>
                      )}
                    </li>
                  )
                })}
              </ul>
            </div>
          )}
          {last ? (
            <>
              <div className="settings__heading">
                <h4>Last test</h4>
                <StatusBadge tone={last.passed ? 'success' : 'danger'}>{last.passed ? 'Passed' : 'Failed'}</StatusBadge>
              </div>
              <p className="settings__help" role="status">
                {back && 'The test has finished. '}
                Tested by {last.tested_by}, <Time at={last.tested_at}>{when(new Date(last.tested_at))}</Time>.{!last.current && ' The settings have changed since then, so it counts no more.'}
              </p>
              {last.found.problem && <p className="notice notice--error">{last.found.problem}</p>}
              {warnings.length > 0 && (
                <ul className="notice" aria-label="What to look at">
                  {warnings.map((w) => (
                    <li key={w}>{w}</li>
                  ))}
                </ul>
              )}
              {last.passed && (
                <dl className="facts" data-tour="sign-in-test-found">
                  {signInFacts(last.found).map(([name, value]) => (
                    <Fragment key={name}>
                      <dt>{name}</dt>
                      <dd>{value}</dd>
                    </Fragment>
                  ))}
                </dl>
              )}
            </>
          ) : (
            <p className="settings__help">Nobody has tested it yet.</p>
          )}
          {failed && (
            <p className="notice notice--error" role="alert">
              {failed}
            </p>
          )}
          {canTest && (
            <div className="page__actions">
              <Button onClick={test} loading={starting} disabled={now.missing.length > 0 || unsaved} data-tour="sign-in-test-start">
                Test sign-in
              </Button>
              <span className="settings__help">
                {unsaved ? 'Save your changes first: the test uses the saved settings.' : 'You sign in at the provider and come back here. It changes nothing.'}
              </span>
            </div>
          )}
        </>
      )}
    </section>
  )
}
