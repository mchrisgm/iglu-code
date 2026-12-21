import { useId, useState } from 'react'
import { Link, useLocation, useNavigate, useOutletContext, useParams } from 'react-router'
import { ApiError, getJSON, sendJSON, type AIProvider, type Me } from '../api/client'
import { Button, Checkbox, EmptyState, ErrorState, Skeleton, TextField } from '../components'
import { bodyOf, draftOf, keptDraft, type AIProviderDraft } from './aiProviderView'
import { idFrom } from './egressSetView'
import { ObjectTabs } from './History'
import { stepUp } from './roleDraft'
import './shell.css'
import { StepUp } from './StepUp'
import { useLoad } from './useLoad'

const manage = 'settings.manage'
const path = '/api/admin/ai-providers'
const back = (
  <Link to="/admin/ai-providers" className="page__back">
    All AI providers
  </Link>
)
const noAccess = <ErrorState title="You don’t have access to AI providers">Reading them needs the policies.read permission.</ErrorState>

/** Admin → AI providers: the AI assistants igloos may reach (spec §12.11). */
export function AIProviders() {
  const me = useOutletContext<Me>()
  const loaded = useLoad(() => getJSON<{ providers: AIProvider[] }>(path))
  return (
    <main className="page">
      <div className="page__section-header">
        <h1>AI providers</h1>
        <div className="page__actions">
          {me.permissions.includes('igloos.read_all') && (
            <Link to="/admin/ai-providers/usage" className="btn btn--secondary" data-tour="ai-providers-usage">
              Usage
            </Link>
          )}
          {me.permissions.includes(manage) && (
            <Link to="/admin/ai-providers/new" className="btn btn--primary" data-tour="ai-providers-new">
              New provider
            </Link>
          )}
        </div>
      </div>
      <p className="page__hint">The AI assistants igloos may reach. Policies say who may use each one; an igloo reaches only the providers its owner chose, and the egress proxy blocks every other provider’s domains.</p>
      {loaded.status === 'loading' && <Skeleton label="Loading AI providers" lines={6} />}
      {loaded.status === 'error' &&
        (loaded.error.status === 403 ? (
          noAccess
        ) : (
          <ErrorState title="Unable to load AI providers" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        ))}
      {loaded.status === 'ready' &&
        (loaded.data.providers.length === 0 ? (
          <EmptyState title="No AI providers yet">Add the AI assistants the firm allows, such as its own AI gateway. Until then no igloo reaches any.</EmptyState>
        ) : (
          <ul className="rows" aria-label="AI providers" data-tour="ai-providers-list">
            {loaded.data.providers.map((p) => (
              <li key={p.id}>
                <div className="rows__title">
                  <Link to={`/admin/ai-providers/${p.id}`}>{p.name}</Link>
                  <span className="rows__source">{p.id}</span>
                </div>
                {p.description && <p className="settings__help">{p.description}</p>}
                <div className="rows__meta">
                  <span>{p.via_gateway ? 'Through the firm’s gateway' : 'Direct'}</span>
                  <span>{p.egress_domains.join(', ')}</span>
                  {!p.enabled && <span>Turned off</span>}
                </div>
              </li>
            ))}
          </ul>
        ))}
    </main>
  )
}

/** Admin → AI providers → one provider, or a new one. */
export function AIProviderPage() {
  const { id = 'new' } = useParams()
  return <ProviderView key={id} id={id} />
}

function ProviderView({ id }: { id: string }) {
  const loaded = useLoad(() => (id === 'new' ? Promise.resolve(undefined) : getJSON<AIProvider>(`${path}/${encodeURIComponent(id)}`)))
  if (loaded.status !== 'ready') {
    return (
      <main className="page">
        {back}
        {loaded.status === 'loading' ? (
          <Skeleton label="Loading the AI provider" lines={8} />
        ) : loaded.error.status === 404 ? (
          <ErrorState title="No such AI provider">Check the address.</ErrorState>
        ) : loaded.error.status === 403 ? (
          noAccess
        ) : (
          <ErrorState title="Unable to load the AI provider" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        )}
      </main>
    )
  }
  return <ProviderEditor provider={loaded.data} onSaved={loaded.retry} />
}

function ProviderEditor({ provider, onSaved }: { provider?: AIProvider; onSaved: () => void }) {
  const me = useOutletContext<Me>()
  const navigate = useNavigate()
  const { pathname } = useLocation()
  const domainsId = useId()
  const extensionsId = useId()
  const [kept] = useState(() => keptDraft(stepUp.take(sessionStorage, pathname)))
  const canEdit = me.permissions.includes(manage)
  const [draft, setDraft] = useState<AIProviderDraft | undefined>(() => kept ?? (provider ? undefined : draftOf(undefined)))
  const [idTouched, setIdTouched] = useState(false)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<ApiError>()
  const [askSignIn, setAskSignIn] = useState(false)
  const save = () => {
    if (!draft) return
    setSaving(true)
    setError(undefined)
    const request = provider
      ? sendJSON<AIProvider>('PATCH', `${path}/${encodeURIComponent(provider.id)}`, { ...bodyOf(draft), version: provider.version })
      : sendJSON<AIProvider>('POST', path, { ...bodyOf(draft), id: draft.id })
    request.then(
      (saved) => {
        setSaving(false)
        if (!provider) return navigate(`/admin/ai-providers/${saved.id}`, { replace: true })
        setDraft(undefined)
        onSaved()
      },
      (e: unknown) => {
        setSaving(false)
        const failure = e instanceof ApiError ? e : new ApiError(0)
        if (failure.code === 'step_up_required') setAskSignIn(true)
        else if (failure.code === 'change_proposed') {
          setDraft(undefined)
          setError(failure)
        } else setError(failure)
      },
    )
  }
  const field = typeof error?.details.field === 'string' ? error.details.field : ''
  const edit = (patch: Partial<AIProviderDraft>) => {
    if (draft) setDraft({ ...draft, ...patch })
    if (field) setError(undefined)
  }
  const failed = (name: string) => (field === name ? error?.detail : undefined)
  return (
    <main className="page">
      {back}
      <div className="page__section-header">
        <h1>{provider ? provider.name : 'New AI provider'}</h1>
        {provider && !draft && canEdit && (
          <Button variant="primary" onClick={() => setDraft(draftOf(provider))} data-tour="ai-provider-edit">
            Edit
          </Button>
        )}
      </div>
      {provider && <ObjectTabs kind="ai_provider" id={provider.id} current="details" />}
      {kept && <p className="notice" role="status">You’re signed in again. Your changes are back: check them and save.</p>}
      {error?.code === 'change_proposed' && (
        <p className="notice" role="status">
          Sent for approval. It applies when a second person approves it. <Link to="/admin/changes">See change requests</Link>
        </p>
      )}
      {draft ? (
        <div className="page__form" data-tour="ai-provider-form">
          <TextField
            label="Name"
            value={draft.name}
            maxLength={100}
            onChange={(e) => edit({ name: e.target.value, id: provider || idTouched ? draft.id : idFrom(e.target.value) })}
            error={failed('name')}
            required
          />
          {!provider && (
            <TextField
              label="ID"
              value={draft.id}
              maxLength={64}
              spellCheck={false}
              help="Policies name the provider by it. It can’t be changed later."
              onChange={(e) => {
                setIdTouched(true)
                edit({ id: e.target.value })
              }}
              error={failed('id')}
              required
            />
          )}
          <TextField label="Description" value={draft.description} maxLength={500} help="Optional. Shown to people when they choose it." onChange={(e) => edit({ description: e.target.value })} error={failed('description')} />
          <Lines id={domainsId} label="Domains" help="One per line, such as api.example.com or *.example.com, with :port when it isn’t 443. Choosing the provider opens these." value={draft.domains} onChange={(v) => edit({ domains: v })} error={failed('egress_domains')} />
          <Lines id={extensionsId} label="Editor extensions" help="Optional. One per line, as publisher.name, such as github.copilot. Choosing the provider allows them." value={draft.extensions} onChange={(v) => edit({ extensions: v })} error={failed('extension_ids')} />
          <TextField label="Data terms link" value={draft.termsURL} maxLength={500} inputMode="url" help="Optional. An https address shown to people when they choose it." onChange={(e) => edit({ termsURL: e.target.value })} error={failed('data_terms_url')} />
          <Checkbox label="Goes through the firm’s AI gateway" note="With gateway-only mode on, only these providers can be reached." checked={draft.viaGateway} onChange={(e) => edit({ viaGateway: e.target.checked })} />
          <Checkbox label="Enabled" note="Turned off, no igloo reaches it and nobody can choose it." checked={draft.enabled} onChange={(e) => edit({ enabled: e.target.checked })} />
        </div>
      ) : (
        provider && (
          <>
            {provider.description && <p className="page__hint">{provider.description}</p>}
            <p className="rows__meta">
              <span className="rows__source">{provider.id}</span>
              <span>Version {provider.version}</span>
              <span>{provider.via_gateway ? 'Through the firm’s gateway' : 'Direct'}</span>
              <span>{provider.enabled ? 'Enabled' : 'Turned off'}</span>
            </p>
            <section aria-label="Domains">
              <h2>Domains</h2>
              <ul className="rows" aria-label="Domains it opens">
                {provider.egress_domains.map((d) => (
                  <li key={d}>{d}</li>
                ))}
              </ul>
            </section>
            <section aria-label="Editor extensions">
              <h2>Editor extensions</h2>
              {provider.extension_ids.length === 0 ? (
                <p className="settings__help">None.</p>
              ) : (
                <ul className="rows" aria-label="Extensions it allows">
                  {provider.extension_ids.map((x) => (
                    <li key={x}>{x}</li>
                  ))}
                </ul>
              )}
            </section>
            <section aria-label="Data terms">
              <h2>Data terms</h2>
              {provider.data_terms_url ? (
                <a href={provider.data_terms_url} target="_blank" rel="noreferrer noopener">
                  {provider.data_terms_url}
                </a>
              ) : (
                <p className="settings__help">No link.</p>
              )}
            </section>
          </>
        )
      )}
      {error && !field && error.code !== 'change_proposed' && (
        <p className="notice notice--error" role="alert">
          {error.detail || 'Unable to save. Check your connection and try again.'}
        </p>
      )}
      {draft && (
        <div className="savebar" role="region" aria-label="Unsaved AI provider">
          <span>{provider ? 'Unsaved changes' : 'New provider, not saved'}</span>
          <Button onClick={() => (provider ? (setDraft(undefined), setError(undefined)) : navigate('/admin/ai-providers'))}>{provider ? 'Discard' : 'Cancel'}</Button>
          <Button variant="primary" loading={saving} onClick={save} data-tour="ai-provider-save">
            {provider ? 'Save provider' : 'Create provider'}
          </Button>
        </div>
      )}
      <StepUp open={askSignIn} onClose={() => setAskSignIn(false)} draft={draft} />
    </main>
  )
}

function Lines({ id, label, help, value, onChange, error }: { id: string; label: string; help: string; value: string; onChange: (v: string) => void; error?: string }) {
  return (
    <div className="field">
      <label className="field__label" htmlFor={id}>
        {label}
      </label>
      <textarea
        id={id}
        className="field__input field__input--area"
        rows={4}
        value={value}
        spellCheck={false}
        aria-describedby={`${id}-help${error ? ` ${id}-error` : ''}`}
        aria-invalid={error ? true : undefined}
        onChange={(e) => onChange(e.target.value)}
      />
      <p id={`${id}-help`} className="field__help">
        {help}
      </p>
      {error && (
        <p id={`${id}-error`} className="field__error" role="alert">
          {error}
        </p>
      )}
    </div>
  )
}
