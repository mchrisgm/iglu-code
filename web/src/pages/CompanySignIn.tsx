import { useState } from 'react'
import { ApiError, getJSON, sendJSON, type CompanySignIn } from '../api/client'
import { Button, Dialog, ErrorState, Skeleton, StatusBadge } from '../components'
import { scopeText, who } from './assignmentView'
import { linkName } from './groupView'
import { counted } from './SettingsEdit'
import { StepUp } from './StepUp'
import { useLoad } from './useLoad'

/** Rules that nobody can act on, because OpenID Connect without SCIM says nothing about managers (extension spec §36.7). */
function ManagerRules({ rules }: { rules: string[] }) {
  return (
    <ul className="rows" aria-label="Rules that need a line manager" data-tour="company-sign-in-managers">
      {rules.map((r) => (
        <li key={r}>
          <span className="rows__wrap">{r}</span>
        </li>
      ))}
    </ul>
  )
}

/** What the change would do, each part only when there is something in it. */
function Consequences({ of }: { of: CompanySignIn }) {
  const { company, other } = of
  return (
    <>
      <p className="settings__help">
        {of.people.length === 0 ? 'Nobody loses a role. ' : ''}
        Every admin is signed out, and roles then count only when people sign in with {other.name}. Other people stay signed in.
      </p>
      {of.people.length > 0 && (
        <>
          <h4>{counted(of.people.length, 'person loses roles', 'people lose roles')}</h4>
          <ul className="rows" aria-label="People who lose roles" data-tour="company-sign-in-people">
            {of.people.map((p) => (
              <li key={p.login}>
                <div className="rows__title">
                  <span>{p.name}</span>
                </div>
                <div className="rows__meta">
                  <span>{p.login}</span>
                  <span>{p.roles.join(', ')}</span>
                </div>
              </li>
            ))}
          </ul>
        </>
      )}
      {of.assignments.length > 0 && (
        <>
          <h4>{counted(of.assignments.length, 'role assignment stops counting', 'role assignments stop counting')}</h4>
          <ul className="rows" aria-label="Role assignments that stop counting">
            {of.assignments.map((a) => (
              <li key={a.id}>
                <div className="rows__title">
                  <span>{a.role.name}</span>
                </div>
                <div className="rows__meta">
                  <span className="rows__long">{who(a)}</span>
                  <span>{scopeText(a.scope)}</span>
                </div>
              </li>
            ))}
          </ul>
        </>
      )}
      {of.links.length > 0 && (
        <>
          <h4>{counted(of.links.length, 'group link stops bringing roles', 'group links stop bringing roles')}</h4>
          <p className="settings__help">People stay members of the group through it.</p>
          <ul className="rows" aria-label="Group links that stop bringing roles">
            {of.links.map((l) => (
              <li key={`${l.group} ${l.link.ref}`}>
                <div className="rows__title">
                  <span>{l.group}</span>
                </div>
                <div className="rows__meta">
                  <span className="rows__long">{linkName(l.link)}</span>
                </div>
              </li>
            ))}
          </ul>
        </>
      )}
      {other.id === 'oidc' && of.manager_rules.length > 0 && (
        <>
          <h4>{counted(of.manager_rules.length, 'rule loses its approver', 'rules lose their approver')}</h4>
          <p className="settings__help">They name only the line manager, whom {other.name} does not tell Iglu. Have it send its people by SCIM, or name somebody else too.</p>
          <ManagerRules rules={of.manager_rules} />
        </>
      )}
      {of.without_account_total > 0 && (
        <>
          <h4>{counted(of.without_account_total, 'person has', 'people have')} no {other.name} account yet</h4>
          <p className="settings__help">They keep signing in with {company.name} for as long as it is a sign-in provider.</p>
          <ul aria-label={`People with no ${other.name} account`} className="notice">
            {of.without_account.map((name, i) => (
              <li key={i}>{name}</li>
            ))}
            {of.without_account_total > of.without_account.length && <li>and {of.without_account_total - of.without_account.length} more</li>}
          </ul>
        </>
      )}
    </>
  )
}

/**
 * Settings → Identity: the provider that says who works at the firm, and the
 * guarded change to the other one (extension spec §35.4). The server decides
 * again when the change is made.
 */
export function CompanySignInPanel({ unsaved }: { unsaved: boolean }) {
  const loaded = useLoad(() => getJSON<CompanySignIn>('/api/admin/company-sign-in'))
  const [asking, setAsking] = useState(false)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<ApiError>()
  const [askSignIn, setAskSignIn] = useState(false)
  const now = loaded.status === 'ready' ? loaded.data : undefined
  const setUp = now?.conditions.find((c) => c.id === 'on_sign_in_page')?.met
  const save = () => {
    setSaving(true)
    setError(undefined)
    sendJSON('PATCH', '/api/admin/settings', { changes: [{ key: 'identity.company_provider', value: now?.other.id }] }).then(
      () => window.location.assign('/sign-in?notice=company'), // this session has just ended
      (e: unknown) => {
        const failed = e instanceof ApiError ? e : new ApiError(0)
        setSaving(false)
        if (failed.code !== 'step_up_required') return setError(failed)
        setAsking(false)
        setAskSignIn(true)
      },
    )
  }

  return (
    <section className="transfer__part" aria-labelledby="company-sign-in-title" data-tour="company-sign-in">
      <div className="settings__heading">
        <h3 id="company-sign-in-title">Company sign-in</h3>
        {now && <StatusBadge tone="neutral">{now.company.name}</StatusBadge>}
      </div>
      {loaded.status === 'loading' && <Skeleton label="Loading the company sign-in" lines={4} />}
      {loaded.status === 'error' && (
        <ErrorState title="Unable to load the company sign-in" onRetry={loaded.retry}>
          {loaded.error.detail || 'Check your connection and try again.'}
        </ErrorState>
      )}
      {now && (
        <>
          <p className="settings__help">
            {now.company.name} says who works here: admin roles count only when people sign in with it, and losing the account there suspends them.
            {!setUp && ` ${now.other.name} can take its place once people can sign in with it.`}
          </p>
          {now.company.id === 'oidc' && now.manager_rules.length > 0 && (
            <>
              <p className="notice notice--error">
                Iglu may not know who somebody’s manager is, since {now.company.name} does not send its people by SCIM. Nobody can then act on these rules, which name only the line manager. Turn on SCIM below, or name somebody else too.
              </p>
              <ManagerRules rules={now.manager_rules} />
            </>
          )}
          {setUp && (
            <>
              <h4>Before {now.other.name} can take its place</h4>
              <ul className="rows" aria-label="Conditions" data-tour="company-sign-in-conditions">
                {now.conditions.map((c) => (
                  <li key={c.id} className="rows__split">
                    <span className="rows__grow">{c.text}</span>
                    <StatusBadge tone={c.met ? 'success' : 'neutral'}>{c.met ? 'Done' : 'Missing'}</StatusBadge>
                  </li>
                ))}
              </ul>
              <details className="settings__groups" data-tour="company-sign-in-preview">
                <summary>What the change would do</summary>
                <Consequences of={now} />
              </details>
              <div className="page__actions">
                <Button
                  onClick={() => {
                    setError(undefined)
                    setAsking(true)
                  }}
                  disabled={!now.ready || unsaved}
                  data-tour="company-sign-in-change"
                >
                  Make {now.other.name} the company sign-in
                </Button>
                {(unsaved || !now.ready) && <span className="settings__help">{unsaved ? 'Save your other changes first.' : 'Everything above has to be done first.'}</span>}
              </div>
            </>
          )}
        </>
      )}
      {now && (
        <Dialog
          open={asking}
          onClose={() => setAsking(false)}
          title={`Make ${now.other.name} the company sign-in?`}
          footer={
            <>
              <Button onClick={() => setAsking(false)}>Cancel</Button>
              <Button variant="danger" loading={saving} onClick={save} data-tour="company-sign-in-confirm">
                Change it and sign out
              </Button>
            </>
          }
        >
          <Consequences of={now} />
          {error && (
            <p className="notice notice--error" role="alert">
              {error.detail || 'Unable to save. Check your connection and try again.'}
            </p>
          )}
        </Dialog>
      )}
      <StepUp open={askSignIn} onClose={() => setAskSignIn(false)} />
    </section>
  )
}
