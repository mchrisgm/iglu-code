import { useState } from 'react'
import { useLocation, useNavigate, useOutletContext, useParams } from 'react-router'
import { getJSON, sendJSON, type Me } from '../api/client'
import { Button, Checkbox, ErrorState, Select, Skeleton, TextArea, TextField } from '../components'
import { idFrom } from './egressSetView'
import { ObjectTabs } from './History'
import { back, noAccess } from './Integrations'
import { authName, connectionBody, connectionDraft, keptConnection, needsCloudID, signIns, ticketing, tools, type ConnectionDraft, type TicketConnection } from './integrationsView'
import { stepUp } from './roleDraft'
import './shell.css'
import { StepUp } from './StepUp'
import { refusal, useChange } from './useChange'
import { useLoad } from './useLoad'

/** Admin → Integrations → one connection, or a new one (spec §13.5). */
export function TicketConnectionPage() {
  const { id = 'new' } = useParams()
  return <ConnectionView key={id} id={id} />
}

function ConnectionView({ id }: { id: string }) {
  const me = useOutletContext<Me>()
  const loaded = useLoad(() => (id === 'new' ? Promise.resolve(undefined) : getJSON<TicketConnection>(`${ticketing}/${encodeURIComponent(id)}`)))
  if (!me.permissions.includes('integrations.manage')) return <main className="page">{noAccess}</main>
  if (loaded.status !== 'ready')
    return (
      <main className="page">
        {back}
        {loaded.status === 'loading' ? (
          <Skeleton label="Loading the connection" lines={8} />
        ) : loaded.error.status === 404 ? (
          <ErrorState title="No such connection">Check the address.</ErrorState>
        ) : (
          <ErrorState title="Unable to load the connection" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        )}
      </main>
    )
  return <ConnectionEditor connection={loaded.data} onSaved={loaded.retry} />
}

function ConnectionEditor({ connection, onSaved }: { connection?: TicketConnection; onSaved: () => void }) {
  const navigate = useNavigate()
  const { pathname } = useLocation()
  const [kept] = useState(() => keptConnection(stepUp.take(sessionStorage, pathname)))
  const [draft, setDraft] = useState<ConnectionDraft | undefined>(() => kept ?? (connection ? undefined : connectionDraft(undefined)))
  const [idTouched, setIdTouched] = useState(false)
  const change = useChange(
    () => {
      if (!connection) return navigate(`/admin/integrations/${draft?.id}`, { replace: true })
      setDraft(undefined)
      onSaved()
    },
    () => (connection ? setDraft(undefined) : navigate('/admin/integrations')),
  )
  const field = change.error?.details.field
  const failed = (name: string) => (field === name ? change.error?.detail : undefined)
  const edit = (patch: Partial<ConnectionDraft>) => draft && setDraft({ ...draft, ...patch })
  const save = () =>
    draft &&
    change.run(() =>
      connection
        ? sendJSON('PATCH', `${ticketing}/${encodeURIComponent(connection.id)}`, { ...connectionBody(draft), version: connection.version })
        : sendJSON('POST', ticketing, { ...connectionBody(draft), id: draft.id, provider: draft.provider }),
    )
  return (
    <main className="page">
      {back}
      <div className="page__section-header">
        <h1>{connection ? connection.name : 'New ticketing connection'}</h1>
        {connection && !draft && (
          <Button onClick={() => setDraft(connectionDraft(connection))} data-tour="ticket-connection-edit">
            Edit
          </Button>
        )}
      </div>
      {connection && <ObjectTabs kind="ticket_integration" id={connection.id} current="details" />}
      {kept && <p className="notice" role="status">You’re signed in again. Your changes are back: check them and save.</p>}
      {draft ? (
        <div className="page__form" data-tour="ticket-connection-form">
          {!connection && (
            <Select
              label="Tool"
              value={draft.provider}
              help="It can’t be changed later."
              error={failed('provider')}
              onChange={(e) => {
                const provider = e.target.value as ConnectionDraft['provider']
                edit({ provider, auth: signIns[provider][0] })
              }}
            >
              {Object.entries(tools).map(([value, name]) => (
                <option key={value} value={value}>
                  {name}
                </option>
              ))}
            </Select>
          )}
          <TextField
            label="Name"
            value={draft.name}
            maxLength={100}
            onChange={(e) => edit({ name: e.target.value, id: connection || idTouched ? draft.id : idFrom(e.target.value) })}
            error={failed('name')}
            required
          />
          {!connection && (
            <TextField
              label="ID"
              value={draft.id}
              maxLength={64}
              spellCheck={false}
              help="Exports and the audit log name the connection by it. It can’t be changed later."
              onChange={(e) => {
                setIdTouched(true)
                edit({ id: e.target.value })
              }}
              error={failed('id')}
              required
            />
          )}
          <TextField
            label="Address"
            value={draft.baseURL}
            maxLength={300}
            inputMode="url"
            spellCheck={false}
            placeholder={draft.provider === 'servicenow' ? 'https://firm.service-now.com' : draft.provider === 'jira_cloud' ? 'https://firm.atlassian.net' : 'https://jira.firm.example'}
            help="Where people open the tool. Links to tickets start with it."
            onChange={(e) => edit({ baseURL: e.target.value })}
            error={failed('base_url')}
            required
          />

          <h2>Signing in</h2>
          <Select label="How Iglu signs in" value={draft.auth} error={failed('auth')} onChange={(e) => edit({ auth: e.target.value as ConnectionDraft['auth'] })}>
            {signIns[draft.provider].map((a) => (
              <option key={a} value={a}>
                {authName(draft.provider, a)}
              </option>
            ))}
          </Select>
          {draft.auth !== 'token' && (
            <TextField
              label={draft.auth === 'oauth' ? 'Client ID' : 'Account'}
              value={draft.username}
              maxLength={200}
              spellCheck={false}
              autoComplete="off"
              onChange={(e) => edit({ username: e.target.value })}
              error={failed('username')}
              required
            />
          )}
          {needsCloudID(draft) && (
            <TextField
              label="Cloud ID"
              value={draft.cloudID}
              maxLength={36}
              spellCheck={false}
              help="The page /_edge/tenant_info of your Jira site shows it."
              onChange={(e) => edit({ cloudID: e.target.value })}
              error={failed('cloud_id')}
              required
            />
          )}
          <TextField
            label="Key Vault secret"
            value={draft.secretRef}
            maxLength={127}
            spellCheck={false}
            help="The name of the secret that holds the client secret, password or token. Iglu never stores or shows the secret itself."
            onChange={(e) => edit({ secretRef: e.target.value })}
            error={failed('secret_ref')}
            required
          />

          <h2>Webhooks</h2>
          <p className="settings__help">Optional. Without them Iglu looks at each open ticket every 2 minutes. With them it looks as soon as the tool says that a ticket changed.</p>
          <TextField
            label="Key Vault secret for webhooks"
            value={draft.webhookSecretRef}
            maxLength={127}
            spellCheck={false}
            help={draft.provider === 'servicenow' ? 'The name of the secret that ServiceNow sends with each message.' : 'The name of the secret that Jira signs each webhook with.'}
            onChange={(e) => edit({ webhookSecretRef: e.target.value })}
            error={failed('webhook_secret_ref')}
          />
          <TextArea
            label="Webhooks may come from"
            rows={3}
            value={draft.webhookIPs}
            spellCheck={false}
            help={`One address or network per line, such as 203.0.113.0/24. ${draft.provider === 'servicenow' ? 'ServiceNow needs at least one, because it does not sign what it sends.' : 'Empty takes them from anywhere, because Jira signs them.'}`}
            onChange={(e) => edit({ webhookIPs: e.target.value })}
            error={failed('webhook_ips')}
          />

          <Checkbox
            label="On"
            note="Turned off, Iglu makes and reads no tickets here. Requests that would become tickets are decided in Iglu."
            checked={draft.enabled}
            onChange={(e) => edit({ enabled: e.target.checked })}
          />
        </div>
      ) : (
        connection && <Details connection={connection} />
      )}
      {change.error && !(typeof field === 'string' && field) && (
        <p className="notice notice--error" role="alert">
          {refusal(change.error)}
        </p>
      )}
      {draft && (
        <div className="savebar" role="region" aria-label="Unsaved ticketing connection">
          <span>{connection ? 'Unsaved changes' : 'New connection, not saved'}</span>
          <Button onClick={() => (connection ? setDraft(undefined) : navigate('/admin/integrations'))}>{connection ? 'Discard' : 'Cancel'}</Button>
          <Button variant="primary" loading={change.busy} onClick={save} data-tour="ticket-connection-save">
            {connection ? 'Save connection' : 'Create connection'}
          </Button>
        </div>
      )}
      <StepUp open={change.askSignIn} onClose={change.closeSignIn} draft={draft} />
    </main>
  )
}

function Details({ connection: c }: { connection: TicketConnection }) {
  const jira = c.provider !== 'servicenow'
  return (
    <>
      <dl className="facts">
        <dt>Tool</dt>
        <dd>{tools[c.provider]}</dd>
        <dt>Address</dt>
        <dd>
          <a href={c.base_url} target="_blank" rel="noreferrer">
            {c.base_url}
          </a>
        </dd>
        <dt>Signs in with</dt>
        <dd>
          {authName(c.provider, c.auth)}
          {c.username && `, as ${c.username}`}
        </dd>
        <dt>Key Vault secret</dt>
        <dd>{c.secret_ref}</dd>
        <dt>State</dt>
        <dd>{c.enabled ? 'On' : 'Off. Requests are decided in Iglu.'}</dd>
      </dl>
      <Test id={c.id} />
      <section aria-labelledby="webhooks-heading">
        <h2 id="webhooks-heading">Webhooks</h2>
        {c.webhook_secret_ref ? (
          <>
            <p className="settings__help">
              {jira
                ? 'In Jira, add a webhook for updated issues with this address and the secret below.'
                : 'In ServiceNow, let a business rule send an outbound REST message with the record’s sys_id to this address. The secret goes in the header X-Iglu-Webhook-Secret.'}
            </p>
            <dl className="facts">
              <dt>Address</dt>
              <dd>{`${location.origin}/webhooks/${jira ? 'jira' : 'servicenow'}`}</dd>
              <dt>Key Vault secret</dt>
              <dd>{c.webhook_secret_ref}</dd>
              <dt>May come from</dt>
              <dd>{c.webhook_ips.join(', ') || 'Anywhere'}</dd>
            </dl>
          </>
        ) : (
          <p className="settings__help">Not set up. Iglu looks at each open ticket every 2 minutes.</p>
        )}
      </section>
    </>
  )
}

function Test({ id }: { id: string }) {
  const [busy, setBusy] = useState(false)
  const [result, setResult] = useState<{ ok: boolean; message: string }>()
  const test = () => {
    setBusy(true)
    sendJSON<{ ok: boolean; message: string }>('POST', `${ticketing}/${encodeURIComponent(id)}/test`)
      .then(setResult, () => setResult({ ok: false, message: 'Unable to run the test. Check your connection and try again.' }))
      .finally(() => setBusy(false))
  }
  return (
    <section aria-labelledby="test-heading">
      <div className="page__section-header">
        <h2 id="test-heading">Test</h2>
        <Button loading={busy} onClick={test} data-tour="ticket-connection-test">
          Test connection
        </Button>
      </div>
      {result ? (
        <p className={`notice${result.ok ? '' : ' notice--error'}`} role={result.ok ? 'status' : 'alert'}>
          {result.message}
        </p>
      ) : (
        <p className="settings__help">Signs in with the saved connection and reads something. It changes nothing in the tool.</p>
      )}
    </section>
  )
}
