import { useState } from 'react'
import { Link, useLocation, useNavigate, useOutletContext, useParams } from 'react-router'
import { ApiError, getJSON, sendJSON, type Me } from '../api/client'
import { Button, Checkbox, EmptyState, ErrorState, Select, Skeleton, TextArea, TextField } from '../components'
import { ObjectTabs } from './History'
import { back, noAccess } from './Integrations'
import {
  keptMapping,
  kindName,
  mappingBody,
  mappingDraft,
  mappingText,
  previewFields,
  sourceText,
  takeConnection,
  ticketing,
  twice,
  type Field,
  type Mapping,
  type MappingDraft,
  type MappingKind,
  type Preview,
  type TicketConnection,
} from './integrationsView'
import { stepUp } from './roleDraft'
import './shell.css'
import { StepUp } from './StepUp'
import { refusal, useChange } from './useChange'
import { useLoad } from './useLoad'

/** Admin → Integrations → what one kind of request becomes (spec §13.5). */
export function TicketMappingPage() {
  const { kind = '' } = useParams()
  return <MappingView key={kind} kind={kind as MappingKind} />
}

function MappingView({ kind }: { kind: MappingKind }) {
  const me = useOutletContext<Me>()
  const loaded = useLoad(() => Promise.all([getJSON<{ connections: TicketConnection[] }>(ticketing), getJSON<{ mappings: Mapping[]; placeholders: string[] }>(`${ticketing}/mappings`)]))
  if (!me.permissions.includes('integrations.manage')) return <main className="page">{noAccess}</main>
  const mapping = loaded.status === 'ready' ? loaded.data[1].mappings.find((m) => m.kind === kind) : undefined
  if (loaded.status !== 'ready' || !mapping)
    return (
      <main className="page">
        {back}
        {loaded.status === 'loading' ? (
          <Skeleton label="Loading the mapping" lines={8} />
        ) : loaded.status === 'ready' ? (
          <ErrorState title="No such kind of request">Check the address.</ErrorState>
        ) : (
          <ErrorState title="Unable to load the mapping" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        )}
      </main>
    )
  const [{ connections }, { placeholders }] = loaded.data
  if (connections.length === 0)
    return (
      <main className="page">
        {back}
        <h1>{kindName[kind]}</h1>
        <EmptyState
          title="No ticketing connections yet"
          action={
            <Link to="/admin/integrations/new" className="btn btn--primary">
              New connection
            </Link>
          }
        >
          Connect ServiceNow or Jira first. Then choose what these requests become there.
        </EmptyState>
      </main>
    )
  return <MappingEditor mapping={mapping} connections={connections} placeholders={placeholders} onSaved={loaded.retry} />
}

function MappingEditor({ mapping, connections, placeholders, onSaved }: { mapping: Mapping; connections: TicketConnection[]; placeholders: string[]; onSaved: () => void }) {
  const { kind } = mapping
  const navigate = useNavigate()
  const { pathname } = useLocation()
  const [kept] = useState(() => keptMapping(stepUp.take(sessionStorage, pathname)))
  const [draft, setDraft] = useState<MappingDraft | undefined>(() => kept ?? (mapping.version ? undefined : takeConnection(mappingDraft(mapping), kind, connections[0], connections)))
  const leave = () => (mapping.version ? setDraft(undefined) : navigate('/admin/integrations'))
  const change = useChange(() => (setDraft(undefined), onSaved()), leave)
  const field = change.error?.details.field
  const failed = (name: string) => (field === name ? change.error?.detail : undefined)
  const edit = (patch: Partial<MappingDraft>) => draft && setDraft({ ...draft, ...patch })
  const save = () => draft && change.run(() => sendJSON('PUT', `${ticketing}/mappings/${kind}`, { ...mappingBody(draft), version: mapping.version }))
  const doubled = draft && (twice(draft.fields) ?? twice(draft.closeFields))
  const connection = connections.find((c) => c.id === (draft?.connection ?? mapping.connection))
  const serviceNow = connection?.provider === 'servicenow'
  const report = kind === 'problem_report'
  const known = placeholders.map((p) => `{${p}}`).join(', ')
  return (
    <main className="page">
      {back}
      <div className="page__section-header">
        <h1>{kindName[kind]}</h1>
        {!draft && (
          <Button onClick={() => setDraft(mappingDraft(mapping))} data-tour="ticket-mapping-edit">
            Edit
          </Button>
        )}
      </div>
      {mapping.version > 0 && <ObjectTabs kind="ticket_mapping" id={kind} current="details" />}
      {kept && <p className="notice" role="status">You’re signed in again. Your changes are back: check them and save.</p>}
      {draft ? (
        <div className="page__form" data-tour="ticket-mapping-form">
          <Checkbox
            label="Create a ticket for each"
            note="Open requests get their tickets too. Turned off, new requests are decided in Iglu."
            checked={draft.createTicket}
            onChange={(e) => edit({ createTicket: e.target.checked })}
          />
          <Select
            label="Connection"
            value={draft.connection}
            error={failed('connection')}
            onChange={(e) => {
              const to = connections.find((c) => c.id === e.target.value)
              if (to) setDraft(takeConnection(draft, kind, to, connections))
            }}
          >
            {connections.map((c) => (
              <option key={c.id} value={c.id}>
                {c.enabled ? c.name : `${c.name} (off)`}
              </option>
            ))}
          </Select>
          <TextField
            label={serviceNow ? 'Table' : 'Project key'}
            value={draft.target}
            maxLength={255}
            spellCheck={false}
            help={serviceNow ? 'Such as incident, sc_request or change_request.' : 'Such as OPS, which starts every issue’s key.'}
            onChange={(e) => edit({ target: e.target.value })}
            error={failed('target')}
            required
          />
          <TextField
            label={serviceNow ? 'Category' : 'Issue type'}
            value={draft.category}
            maxLength={100}
            help={serviceNow ? 'Optional. The value the category field stores, for tables that have one.' : 'As the project names it, such as Task.'}
            onChange={(e) => edit({ category: e.target.value })}
            error={failed('category')}
            required={!serviceNow}
          />

          <section aria-labelledby="fields-heading">
            <h2 id="fields-heading">Fields</h2>
            <p className="settings__help rows__wrap">A value is text that can name {known}. Fields that take an object, such as Jira’s priority, get it as JSON: {'{"name": "High"}'}.</p>
            <Fields fields={draft.fields} onChange={(fields) => edit({ fields })} error={failed('fields')} label="Fields" />
          </section>

          {!report && (
            <section aria-labelledby="source-heading">
              <h2 id="source-heading">Who decides</h2>
              <Select label="Decided in" value={draft.source} error={failed('approval_source')} help={sourceHelp[draft.source]} onChange={(e) => edit({ source: e.target.value as Mapping['approval_source'] })}>
                <option value="iglu">Iglu</option>
                <option value="ticket">The ticket</option>
                {/* Nobody decides an invitation in Iglu: without a deciding ticket it goes out at once. */}
                {(kind !== 'collab_invite' || draft.source === 'either') && <option value="either">Either, whichever comes first</option>}
              </Select>
              {draft.source !== 'iglu' && (
                <>
                  {serviceNow && (
                    <TextField
                      label="Field with the decision"
                      value={draft.stateField}
                      maxLength={80}
                      spellCheck={false}
                      help="Such as approval. Iglu reads who decided from the ticket’s approval records."
                      onChange={(e) => edit({ stateField: e.target.value })}
                      error={failed('state_field')}
                      required
                    />
                  )}
                  <TextArea label={serviceNow ? 'Values that mean yes' : 'Statuses that mean yes'} rows={2} value={draft.approved} help="One per line." onChange={(e) => edit({ approved: e.target.value })} error={failed('approved_states')} />
                  <TextArea label={serviceNow ? 'Values that mean no' : 'Statuses that mean no'} rows={2} value={draft.rejected} help="One per line." onChange={(e) => edit({ rejected: e.target.value })} error={failed('rejected_states')} />
                </>
              )}
            </section>
          )}

          <section aria-labelledby="closing-heading">
            <h2 id="closing-heading">When it is over</h2>
            <TextField
              label={serviceNow ? 'Closed state' : 'Closed status'}
              value={draft.closedState}
              maxLength={100}
              help={`${serviceNow ? 'The value the state field stores for a closed record, often a number: the field’s choice list shows it.' : 'The status that Iglu moves the issue to.'} Empty leaves closing to people.${report ? ' A ticket that people put in this state closes its report.' : ''}`}
              onChange={(e) => edit({ closedState: e.target.value })}
              error={failed('closed_state')}
            />
            {draft.closedState.trim() && (
              <>
                <p className="settings__help">What else to set then, such as {serviceNow ? 'close_notes' : 'resolution'}. Values can also name {'{outcome}, {decided_by} and {comment}'}.</p>
                <Fields fields={draft.closeFields} onChange={(closeFields) => edit({ closeFields })} error={failed('close_fields')} label="Fields set when it is over" />
              </>
            )}
          </section>
        </div>
      ) : (
        <Details mapping={mapping} connections={connections} />
      )}
      <PreviewTicket key={mapping.version} body={() => ({ ...(draft ? mappingBody(draft) : mappingBody(mappingDraft(mapping))), kind })} />
      {doubled && (
        <p className="notice notice--error" role="alert">
          The field {doubled} is there twice. Take one out.
        </p>
      )}
      {change.error && !(typeof field === 'string' && field) && (
        <p className="notice notice--error" role="alert">
          {refusal(change.error)}
        </p>
      )}
      {draft && (
        <div className="savebar" role="region" aria-label="Unsaved ticket mapping">
          <span>{mapping.version ? 'Unsaved changes' : 'New mapping, not saved'}</span>
          <Button onClick={leave}>{mapping.version ? 'Discard' : 'Cancel'}</Button>
          <Button variant="primary" loading={change.busy} disabled={Boolean(doubled)} onClick={save} data-tour="ticket-mapping-save">
            Save mapping
          </Button>
        </div>
      )}
      <StepUp open={change.askSignIn} onClose={change.closeSignIn} draft={draft} />
    </main>
  )
}

const sourceHelp: Record<Mapping['approval_source'], string> = {
  iglu: 'The ticket is for the record. Iglu closes it when the request is decided.',
  ticket: 'Iglu waits for the ticket. Nobody can decide in Iglu. A decision by the requester, or by someone who may not decide for them, is refused.',
  either: 'People can decide in Iglu or on the ticket. The first decision counts.',
}

/** Ticket fields and their values, with one empty field to add on request. */
function Fields({ fields, onChange, error, label }: { fields: Field[]; onChange: (fields: Field[]) => void; error?: string; label: string }) {
  const set = (i: number, patch: Partial<Field>) => onChange(fields.map((f, j) => (j === i ? { ...f, ...patch } : f)))
  return (
    <>
      {fields.length > 0 && (
        <ul className="rows" aria-label={label}>
          {fields.map((f, i) => (
            <li key={i} className="ticketfield">
              <TextField label="Field" value={f.name} maxLength={80} spellCheck={false} onChange={(e) => set(i, { name: e.target.value })} />
              <TextArea label="Value" rows={f.value.includes('\n') ? 6 : 2} value={f.value} maxLength={4000} onChange={(e) => set(i, { value: e.target.value })} />
              <Button onClick={() => onChange(fields.filter((_, j) => j !== i))} aria-label={`Remove ${f.name || 'this field'}`}>
                Remove
              </Button>
            </li>
          ))}
        </ul>
      )}
      {error && (
        <p className="field__error" role="alert">
          {error}
        </p>
      )}
      <Button className="page__add" onClick={() => onChange([...fields, { name: '', value: '' }])}>
        Add a field
      </Button>
    </>
  )
}

function Details({ mapping: m, connections }: { mapping: Mapping; connections: TicketConnection[] }) {
  const serviceNow = connections.find((c) => c.id === m.connection)?.provider === 'servicenow'
  return (
    <>
      <p className="page__hint">{mappingText(m, connections)}</p>
      <dl className="facts">
        <dt>Connection</dt>
        <dd>
          <Link to={`/admin/integrations/${m.connection}`}>{connections.find((c) => c.id === m.connection)?.name ?? m.connection}</Link>
        </dd>
        <dt>{serviceNow ? 'Table' : 'Project'}</dt>
        <dd>{m.target}</dd>
        {m.category && (
          <>
            <dt>{serviceNow ? 'Category' : 'Issue type'}</dt>
            <dd>{m.category}</dd>
          </>
        )}
        {m.approval_source !== 'iglu' && (
          <>
            <dt>Decided in</dt>
            <dd>{sourceText[m.approval_source]}</dd>
            {m.state_field && (
              <>
                <dt>Field with the decision</dt>
                <dd>{m.state_field}</dd>
              </>
            )}
            <dt>Means yes</dt>
            <dd>{m.approved_states.join(', ')}</dd>
            <dt>Means no</dt>
            <dd>{m.rejected_states.join(', ')}</dd>
          </>
        )}
        <dt>When it is over</dt>
        <dd>{m.closed_state ? `The ticket becomes ${m.closed_state}` : 'People close the ticket'}</dd>
      </dl>
    </>
  )
}

/** The ticket a sample request would become, as the tool would get it: plain text, because neither tool reads Markdown there. */
function PreviewTicket({ body }: { body: () => object }) {
  const [busy, setBusy] = useState(false)
  const [shown, setShown] = useState<Preview | string>()
  const preview = () => {
    setBusy(true)
    sendJSON<Preview>('POST', `${ticketing}/mappings/preview`, body())
      .then(setShown, (e: unknown) => setShown((e instanceof ApiError && e.detail) || 'Unable to show a preview. Check your connection and try again.'))
      .finally(() => setBusy(false))
  }
  return (
    <section aria-labelledby="preview-heading" data-tour="ticket-preview">
      <div className="page__section-header">
        <h2 id="preview-heading">Preview</h2>
        <Button loading={busy} onClick={preview}>
          Preview with a sample request
        </Button>
      </div>
      {!shown && <p className="settings__help">Shows the ticket that a made-up request would become. Nothing is sent to the tool.</p>}
      {typeof shown === 'string' && (
        <p className="notice notice--error" role="alert">
          {shown}
        </p>
      )}
      {shown && typeof shown !== 'string' && (
        <dl className="facts">
          <dt>Where</dt>
          <dd>{[shown.connection, shown.target, shown.category].filter(Boolean).join(', ')}</dd>
          {previewFields(shown.fields).map(([name, value]) => (
            <Pair key={name} name={name} value={value} />
          ))}
        </dl>
      )}
    </section>
  )
}

const Pair = ({ name, value }: { name: string; value: string }) => (
  <>
    <dt>{name}</dt>
    <dd className="problem__text">{value}</dd>
  </>
)
