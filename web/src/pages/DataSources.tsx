import { useId, useState } from 'react'
import { Link, useNavigate, useOutletContext, useParams } from 'react-router'
import { ApiError, getJSON, sendJSON, type CABundle, type Me } from '../api/client'
import { Button, Checkbox, Dialog, EmptyState, ErrorState, Select, Skeleton, StatusBadge, TextField } from '../components'
import {
  anonymousWarning,
  authModeNames,
  authModesFor,
  authModesText,
  bodyOf,
  bytesText,
  configFields,
  draftOf,
  needsMicrosoft,
  slugFrom,
  typeNames,
  viaText,
  withClassification,
  withType,
  type ConfigField,
  type DataAccessHolder,
  type DataSource,
  type DataSourceDraft,
  type DataSourceProbe,
  type DataSourceType,
} from './dataSourceView'
import { FindPerson } from './GiveRole'
import { ObjectTabs } from './History'
import './shell.css'
import { StepUp, useKept } from './StepUp'
import { useLoad } from './useLoad'
import { useMicrosoft } from './useMicrosoft'
import { Nudge } from './Nudge'
import { dateFormat, dayText } from '../time'

const manage = 'catalog.data.manage'
const environments = ['dev', 'test', 'uat', 'prod']
const classifications = ['public', 'internal', 'confidential', 'restricted']
const day = dateFormat({ dateStyle: 'medium' }).format
const back = (
  <Link to="/admin/data-sources" className="page__back">
    All data sources
  </Link>
)
const noAccess = <ErrorState title="You don’t have access to data sources">Reading the catalogue needs the policies.read permission.</ErrorState>

export function Environment({ env }: { env: string }) {
  return env === 'prod' ? <StatusBadge tone="danger">PROD</StatusBadge> : <span>{env.toUpperCase()}</span>
}

/** Admin → Data sources: every firm data source igloos can be given (spec §8.1). */
export function DataSources() {
  const me = useOutletContext<Me>()
  const loaded = useLoad(() => getJSON<{ sources: DataSource[] }>('/api/admin/data-sources'))
  const [q, setQ] = useState('')
  const [env, setEnv] = useState('')
  const wanted = q.trim().toLowerCase()
  const shown = loaded.status === 'ready' ? loaded.data.sources.filter((s) => (!env || s.environment === env) && `${s.name} ${s.slug} ${s.tags.join(' ')}`.toLowerCase().includes(wanted)) : []
  return (
    <main className="page">
      <div className="page__section-header">
        <h1>Data sources</h1>
        <div className="settings__actions">
          {me.permissions.includes('data.report.read') && (
            <Link to="/admin/data-sources/report" className="btn" data-tour="data-sources-report">
              Access report
            </Link>
          )}
          {me.permissions.includes(manage) && (
            <Link to="/admin/data-sources/new" className="btn btn--primary" data-tour="data-sources-new">
              New data source
            </Link>
          )}
        </div>
      </div>
      <p className="page__hint">Drives, databases, storage and APIs igloos can be given. Policies say who may use each one; owners approve requests and review access.</p>
      <Nudge feature="data-sources" tutorial="add-data-source" />
      {loaded.status === 'loading' && <Skeleton label="Loading data sources" lines={6} />}
      {loaded.status === 'error' &&
        (loaded.error.status === 403 ? (
          noAccess
        ) : (
          <ErrorState title="Unable to load data sources" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        ))}
      {loaded.status === 'ready' &&
        (loaded.data.sources.length === 0 ? (
          <EmptyState title="No data sources yet">Add the firm’s first share, database or API, then write a data access rule in a policy.</EmptyState>
        ) : (
          <>
            <div className="filters" role="search" aria-label="Filter data sources" data-tour="data-sources-filters">
              <TextField label="Find" type="search" value={q} onChange={(e) => setQ(e.target.value)} placeholder="Name, slug or tag" />
              <Select label="Environment" value={env} onChange={(e) => setEnv(e.target.value)}>
                <option value="">All</option>
                {environments.map((e) => (
                  <option key={e} value={e}>
                    {e.toUpperCase()}
                  </option>
                ))}
              </Select>
            </div>
            {shown.length === 0 ? (
              <EmptyState title="No data sources match">Clear the filters to see them all.</EmptyState>
            ) : (
              <ul className="rows" aria-label="Data sources" data-tour="data-sources-list">
                {shown.map((s) => (
                  <li key={s.id}>
                    <div className="rows__title">
                      <Link to={`/admin/data-sources/${s.slug}`}>{s.name}</Link>
                      <span className="rows__source">{s.slug}</span>
                    </div>
                    <div className="rows__meta">
                      <span>{typeNames[s.type]}</span>
                      <Environment env={s.environment} />
                      <span>{s.classification}</span>
                      {!s.enabled && <StatusBadge tone="neutral">Disabled</StatusBadge>}
                      {needsMicrosoft(s.auth_modes, me.microsoft) && <StatusBadge tone="danger">Needs a Microsoft account</StatusBadge>}
                      <span>{s.owners.map((o) => s.people?.[o] ?? 'Unknown').join(', ')}</span>
                    </div>
                  </li>
                ))}
              </ul>
            )}
          </>
        ))}
    </main>
  )
}

/** Admin → Data sources → one source, or a new one. */
export function DataSourcePage() {
  const { slug = 'new' } = useParams()
  return <DataSourceView key={slug} slug={slug} />
}

function DataSourceView({ slug }: { slug: string }) {
  const loaded = useLoad(() => (slug === 'new' ? Promise.resolve(undefined) : getJSON<DataSource>(`/api/admin/data-sources/${encodeURIComponent(slug)}`)))
  if (loaded.status === 'ready') return <DataSourceEditor source={loaded.data} onSaved={loaded.retry} />
  // An owner or steward without policies.read still sees who has access.
  if (loaded.status === 'error' && loaded.error.status === 403)
    return (
      <main className="page">
        <h1>{slug}</h1>
        <p className="page__hint">You see who can use this source as one of its owners or its steward.</p>
        <WhoHasAccess slug={slug} canRevoke ownerGrant />
      </main>
    )
  return (
    <main className="page">
      {back}
      {loaded.status === 'loading' ? (
        <Skeleton label="Loading the data source" lines={8} />
      ) : loaded.error.status === 404 ? (
        <ErrorState title="No such data source">It may have been deleted.</ErrorState>
      ) : (
        <ErrorState title="Unable to load the data source" onRetry={loaded.retry}>
          Check your connection and try again.
        </ErrorState>
      )}
    </main>
  )
}

function DataSourceEditor({ source, onSaved }: { source?: DataSource; onSaved: () => void }) {
  const me = useOutletContext<Me>()
  const navigate = useNavigate()
  const mine = { id: me.id, name: me.display_name }
  const [kept, version] = useKept((draft) => draft as DataSourceDraft | undefined, source?.version)
  const canEdit = me.permissions.includes(manage)
  const [draft, setDraft] = useState<DataSourceDraft | undefined>(() => kept ?? (source ? undefined : draftOf(undefined, mine)))
  const [slugTouched, setSlugTouched] = useState(false)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<ApiError>()
  const [askSignIn, setAskSignIn] = useState(false)
  const [deleting, setDeleting] = useState(false)
  const refused = (e: unknown) => {
    const failure = e instanceof ApiError ? e : new ApiError(0)
    if (failure.code === 'step_up_required') setAskSignIn(true)
    else setError(failure)
  }
  const save = () => {
    if (!draft) return
    setSaving(true)
    setError(undefined)
    const body = bodyOf(draft)
    const request = source
      ? sendJSON<DataSource>('PUT', `/api/admin/data-sources/${source.slug}`, { ...body, version })
      : sendJSON<DataSource>('POST', '/api/admin/data-sources', { ...body, slug: draft.slug })
    request.then(
      (saved) => {
        setSaving(false)
        if (!source) return navigate(`/admin/data-sources/${saved.slug}`, { replace: true })
        setDraft(undefined)
        onSaved()
      },
      (e: unknown) => {
        setSaving(false)
        refused(e)
      },
    )
  }
  const remove = () => {
    if (!source) return
    setSaving(true)
    sendJSON('DELETE', `/api/admin/data-sources/${source.slug}`).then(
      () => navigate('/admin/data-sources'),
      (e: unknown) => {
        setSaving(false)
        setDeleting(false)
        refused(e)
      },
    )
  }
  const field = typeof error?.details.field === 'string' ? error.details.field : ''
  const failed = (name: string) => (field === name ? error?.detail : undefined)
  const edit = (next: DataSourceDraft) => {
    setDraft(next)
    if (field) setError(undefined)
  }
  return (
    <main className="page">
      {back}
      <div className="page__section-header">
        <h1>{source ? source.name : 'New data source'}</h1>
        {source && !draft && canEdit && (
          <div className="settings__actions">
            <Button onClick={() => setDeleting(true)}>Delete</Button>
            <Button variant="primary" onClick={() => setDraft(draftOf(source, mine))} data-tour="data-source-edit">
              Edit
            </Button>
          </div>
        )}
      </div>
      {source && <ObjectTabs kind="data_source" id={source.slug} current="details" />}
      {kept && <p className="notice" role="status">You’re signed in again. Your changes are back: check them and save.</p>}
      {draft ? (
        <DataSourceForm draft={draft} isNew={!source} edit={edit} failed={failed} slugTouched={slugTouched} touchSlug={() => setSlugTouched(true)} />
      ) : (
        source && <DataSourceDetails source={source} canEdit={canEdit} />
      )}
      {error && !field && (
        <p className="notice notice--error" role="alert">
          {error.detail || 'Unable to save. Check your connection and try again.'}
        </p>
      )}
      {draft && (
        <div className="savebar" role="region" aria-label="Unsaved data source">
          <span>{source ? 'Unsaved changes' : 'New data source, not saved'}</span>
          <Button onClick={() => (source ? (setDraft(undefined), setError(undefined)) : navigate('/admin/data-sources'))}>{source ? 'Discard' : 'Cancel'}</Button>
          <Button variant="primary" loading={saving} onClick={save} data-tour="data-source-save">
            {source ? 'Save data source' : 'Create data source'}
          </Button>
        </div>
      )}
      {deleting && source && (
        <Dialog
          open
          onClose={() => setDeleting(false)}
          title={`Delete ${source.name}`}
          footer={
            <>
              <Button onClick={() => setDeleting(false)}>Cancel</Button>
              <Button variant="danger" loading={saving} onClick={remove}>
                Delete data source
              </Button>
            </>
          }
        >
          <p>Its grants, requests and attachments go with it, and igloos lose it at their next check. To stop its use for now, edit it and turn it off instead.</p>
        </Dialog>
      )}
      <StepUp open={askSignIn} onClose={() => setAskSignIn(false)} draft={draft} version={version} />
    </main>
  )
}

type FormProps = {
  draft: DataSourceDraft
  isNew: boolean
  edit: (d: DataSourceDraft) => void
  failed: (field: string) => string | undefined
  slugTouched: boolean
  touchSlug: () => void
}

export function DataSourceForm({ draft, isNew, edit, failed, slugTouched, touchSlug }: FormProps) {
  const microsoft = useMicrosoft()
  const [choosingOwner, setChoosingOwner] = useState(false)
  const groups = useLoad(() => getJSON<{ groups: { id: string; name: string }[] }>('/api/admin/groups').then((r) => r.groups))
  const set = (patch: Partial<DataSourceDraft>) => edit({ ...draft, ...patch })
  const hasHost = configFields[draft.type].some((f) => f.key === 'host')
  return (
    <div className="page__form" data-tour="data-source-form">
      <h2>About it</h2>
      <TextField
        label="Name"
        value={draft.name}
        maxLength={100}
        required
        error={failed('name')}
        onChange={(e) => set({ name: e.target.value, slug: isNew && !slugTouched ? slugFrom(e.target.value) : draft.slug })}
      />
      {isNew && (
        <TextField
          label="Slug"
          value={draft.slug}
          maxLength={48}
          spellCheck={false}
          required
          help="Rules, igloos and files name the source by it, as in /mnt/drives/<slug>; Windows igloos show a drive under a letter. It can’t be changed later."
          error={failed('slug')}
          onChange={(e) => {
            touchSlug()
            set({ slug: e.target.value })
          }}
        />
      )}
      <TextField label="Description" value={draft.description} maxLength={2000} help="Optional. What is in it, for people choosing data." error={failed('description')} onChange={(e) => set({ description: e.target.value })} />
      {isNew ? (
        <Select label="Type" value={draft.type} onChange={(e) => edit(withType(draft, e.target.value as DataSourceType))} help="It can’t be changed later." data-tour="data-source-type">
          {Object.entries(typeNames).map(([t, name]) => (
            <option key={t} value={t}>
              {name}
            </option>
          ))}
        </Select>
      ) : (
        <p className="rows__meta">
          <span>Type: {typeNames[draft.type]}</span>
        </p>
      )}
      <Select label="Environment" value={draft.environment} error={failed('environment')} onChange={(e) => set({ environment: e.target.value })}>
        {environments.map((e) => (
          <option key={e} value={e}>
            {e.toUpperCase()}
          </option>
        ))}
      </Select>
      <Select label="Classification" value={draft.classification} error={failed('classification')} onChange={(e) => edit(withClassification(draft, e.target.value))}>
        {classifications.map((c) => (
          <option key={c} value={c}>
            {c}
          </option>
        ))}
      </Select>

      <h2>Connection</h2>
      {configFields[draft.type].map((f) => (
        <ConfigInput
          key={f.key}
          field={f}
          value={draft.config[f.key]}
          error={failed(`config.${f.key}`) ?? (f.key === 'host' ? failed('config') : undefined)}
          onChange={(v) => set({ config: { ...draft.config, [f.key]: v } })}
        />
      ))}
      {!hasHost && failed('config') && <p className="field__error">{failed('config')}</p>}

      <h2>Signing in</h2>
      <fieldset className="checks" data-tour="data-source-auth-modes">
        <legend>Ways to sign in</legend>
        {authModesFor[draft.type].filter((m) => m !== 'entra_token' || microsoft || draft.auth_modes.includes(m)).map((m) => (
          <Checkbox
            key={m}
            label={authModeNames[m]}
            checked={draft.auth_modes.includes(m)}
            onChange={(e) => set({ auth_modes: e.target.checked ? [...draft.auth_modes, m] : draft.auth_modes.filter((x) => x !== m) })}
          />
        ))}
      </fieldset>
      {failed('auth_modes') && <p className="field__error">{failed('auth_modes')}</p>}
      {anonymousWarning(draft.auth_modes) && (
        <p className="notice" role="status">
          {anonymousWarning(draft.auth_modes)}
        </p>
      )}
      {draft.auth_modes.includes('service') && (
        <>
          <TextField
            label="Name in the secrets store, read"
            value={draft.secret_read}
            maxLength={127}
            spellCheck={false}
            help="The name of the secret that holds the read-only service account. Iglu never shows the secret itself."
            error={failed('secrets.read') ?? failed('secrets')}
            onChange={(e) => set({ secret_read: e.target.value })}
          />
          <TextField
            label="Name in the secrets store, read and write"
            value={draft.secret_read_write}
            maxLength={127}
            spellCheck={false}
            help="Optional. Only for sources people may write to."
            error={failed('secrets.read_write')}
            onChange={(e) => set({ secret_read_write: e.target.value })}
          />
        </>
      )}

      <h2>Who looks after it</h2>
      <div className="field">
        <span className="field__label">Owners</span>
        <ul className="rows" aria-label="Owners chosen">
          {draft.owners.map((o) => (
            <li key={o.id} className="rows__split">
              <div>
                <span>{o.name}</span>
              </div>
              <Button disabled={draft.owners.length === 1} onClick={() => set({ owners: draft.owners.filter((x) => x.id !== o.id) })} aria-label={`Remove ${o.name} as an owner`}>
                Remove
              </Button>
            </li>
          ))}
        </ul>
        {failed('owners') && <p className="field__error">{failed('owners')}</p>}
      </div>
      {choosingOwner ? (
        <FindPerson
          label="Add an owner"
          help="Owners approve requests and review access each quarter. Search by name, email or login."
          tour="data-source-owner-search"
          onChoose={(p) => {
            if (!draft.owners.some((o) => o.id === p.id)) set({ owners: [...draft.owners, { id: p.id, name: p.name }] })
            setChoosingOwner(false)
          }}
        />
      ) : (
        <Button onClick={() => setChoosingOwner(true)} data-tour="data-source-add-owner">
          Add an owner
        </Button>
      )}
      <Select
        label="Steward"
        value={draft.steward}
        error={failed('steward')}
        help={groups.status === 'error' ? 'Listing groups needs groups.read, so the steward stays as it is.' : 'Optional. A group whose members see who uses the source.'}
        disabled={groups.status !== 'ready'}
        onChange={(e) => set({ steward: e.target.value })}
      >
        <option value="">No steward</option>
        {groups.status === 'ready' &&
          groups.data.map((g) => (
            <option key={g.id} value={g.id}>
              {g.name}
            </option>
          ))}
        {groups.status !== 'ready' && draft.steward && <option value={draft.steward}>The current steward</option>}
      </Select>
      <Checkbox label="Owners may grant access directly" note="Without a policy change, for a set number of days." checked={draft.owner_can_grant} onChange={(e) => set({ owner_can_grant: e.target.checked })} />
      <TextField label="Review by" type="date" value={draft.review_due} help="Optional. When the owners next check who has access." error={failed('review_due')} onChange={(e) => set({ review_due: e.target.value })} />

      <h2>Finding it</h2>
      <Checkbox
        label="Listed to everyone"
        note={draft.classification === 'restricted' ? 'Restricted sources are listed only to people granted them.' : 'People can ask for it even when no rule gives it to them.'}
        checked={draft.discoverable}
        onChange={(e) => set({ discoverable: e.target.checked })}
      />
      <TextField label="Tags" value={draft.tags} help="Optional, separated by commas. Rules can choose sources by tag." error={failed('tags')} onChange={(e) => set({ tags: e.target.value })} />
      <TextField label="Documentation link" type="url" value={draft.docs_url} help="Optional." error={failed('docs_url')} onChange={(e) => set({ docs_url: e.target.value })} />
      <Select
        label="Barrier side"
        value={draft.barrier_side}
        error={failed('barrier_side')}
        help={
          groups.status === 'error'
            ? 'Listing groups needs groups.read, so the barrier side stays as it is.'
            : 'Optional. Puts the source on this group’s side of the information barriers. People on the other side are never given access.'
        }
        disabled={groups.status !== 'ready'}
        onChange={(e) => set({ barrier_side: e.target.value })}
      >
        <option value="">No side</option>
        {groups.status === 'ready' &&
          groups.data.map((g) => (
            <option key={g.id} value={g.id}>
              {g.name}
            </option>
          ))}
        {draft.barrier_side && !(groups.status === 'ready' && groups.data.some((g) => g.id === draft.barrier_side)) && (
          <option value={draft.barrier_side}>{groups.status === 'ready' ? `${draft.barrier_side} (not a group, so no side)` : 'The current side'}</option>
        )}
      </Select>
      <Checkbox label="In use" note="Turning it off takes it out of every igloo within a minute and tells the people who had it." checked={draft.enabled} onChange={(e) => set({ enabled: e.target.checked })} />
    </div>
  )
}

function ConfigInput({ field: f, value, error, onChange }: { field: ConfigField; value: string | boolean | undefined; error?: string; onChange: (v: string | boolean) => void }) {
  const id = useId()
  const text = typeof value === 'string' ? value : ''
  if (f.kind === 'bool') return <Checkbox label={f.label} note={f.help} checked={value === true} onChange={(e) => onChange(e.target.checked)} />
  if (f.kind === 'bundle') return <BundleSelect field={f} value={text} error={error} onChange={onChange} />
  if (f.kind === 'choice')
    return (
      <Select label={f.label} value={text} help={f.help} error={error} onChange={(e) => onChange(e.target.value)}>
        {f.choices?.map((c) => (
          <option key={c} value={c}>
            {c || 'Any'}
          </option>
        ))}
      </Select>
    )
  if (f.kind === 'lines' || f.kind === 'pairs')
    return (
      <div className="field">
        <label className="field__label" htmlFor={id}>
          {f.label}
        </label>
        <textarea
          id={id}
          className="field__input field__input--area"
          rows={3}
          value={text}
          placeholder={f.placeholder}
          spellCheck={false}
          maxLength={10_000}
          aria-invalid={error ? true : undefined}
          aria-describedby={`${id}-note`}
          onChange={(e) => onChange(e.target.value)}
        />
        <p id={`${id}-note`} className={error ? 'field__error' : 'field__help'}>
          {error ?? f.help}
        </p>
      </div>
    )
  return (
    <TextField
      label={f.label}
      type={f.kind === 'number' ? 'number' : 'text'}
      inputMode={f.kind === 'number' ? 'numeric' : undefined}
      value={text}
      placeholder={f.placeholder}
      spellCheck={false}
      required={f.required}
      help={f.help}
      error={error}
      onChange={(e) => onChange(e.target.value)}
    />
  )
}

function BundleSelect({ field: f, value, error, onChange }: { field: ConfigField; value: string; error?: string; onChange: (v: string) => void }) {
  const bundles = useLoad(() => getJSON<{ bundles: CABundle[] }>('/api/admin/ca-bundles').then((r) => r.bundles))
  return (
    <Select label={f.label} value={value} help={f.help} error={error} disabled={bundles.status === 'loading'} onChange={(e) => onChange(e.target.value)}>
      <option value="">The system’s CAs</option>
      {bundles.status === 'ready' &&
        bundles.data.map((b) => (
          <option key={b.id} value={b.id}>
            {b.name}
          </option>
        ))}
      {bundles.status !== 'ready' && value && <option value={value}>{value}</option>}
    </Select>
  )
}

/** A setting as the details list shows it. */
function shownValue(v: unknown): string {
  if (v === true) return 'Yes'
  if (Array.isArray(v)) return v.join(', ')
  if (v && typeof v === 'object')
    return Object.entries(v)
      .map(([k, x]) => `${k}=${x}`)
      .join('; ')
  return String(v)
}

function DataSourceDetails({ source: s, canEdit }: { source: DataSource; canEdit: boolean }) {
  const microsoft = useMicrosoft()
  const settings = configFields[s.type].filter((f) => {
    const v = s.config[f.key]
    return v !== undefined && v !== '' && v !== false && !(Array.isArray(v) && v.length === 0)
  })
  const secrets = [s.secrets.read && `${s.secrets.read} (read)`, s.secrets.read_write && `${s.secrets.read_write} (read and write)`].filter(Boolean)
  return (
    <>
      {s.description && <p className="page__hint">{s.description}</p>}
      {needsMicrosoft(s.auth_modes, microsoft) && (
        <p className="notice" data-tour="data-source-needs-microsoft">
          Needs a Microsoft account. Nobody can attach this source, because it takes only Entra tokens and Microsoft sign-in is not set up here. Let it sign in with a service account to open it.
        </p>
      )}
      <p className="rows__meta">
        <span className="rows__source">{s.slug}</span>
        <span>{typeNames[s.type]}</span>
        <Environment env={s.environment} />
        <span>{s.classification}</span>
        {s.enabled ? <StatusBadge tone="running">In use</StatusBadge> : <StatusBadge tone="neutral">Disabled</StatusBadge>}
        <span>Version {s.version}</span>
      </p>
      <dl className="facts" data-tour="data-source-facts">
        {settings.flatMap((f) => [
          <dt key={`${f.key}-t`}>{f.label}</dt>,
          <dd key={`${f.key}-d`}>
            <code className="rows__wrap">{shownValue(s.config[f.key])}</code>
          </dd>,
        ])}
        <dt>Connects to</dt>
        <dd>{s.targets.map((t) => `${t.host}:${t.port}${t.proxied ? ' (through the egress proxy)' : ''}`).join(', ') || 'Nowhere yet'}</dd>
        <dt>Sign-in</dt>
        <dd>{authModesText(s.auth_modes, microsoft)}</dd>
        {secrets.length > 0 && (
          <>
            <dt>Names in the secrets store</dt>
            <dd>{secrets.join(', ')}</dd>
          </>
        )}
        <dt>Owners</dt>
        <dd>{s.owners.map((o) => s.people?.[o] ?? 'Unknown').join(', ')}</dd>
        {s.steward && (
          <>
            <dt>Steward</dt>
            <dd>{s.people?.[s.steward] ?? 'A group'}</dd>
          </>
        )}
        <dt>Listed to everyone</dt>
        <dd>{s.discoverable ? 'Yes' : 'No'}</dd>
        <dt>Owners grant directly</dt>
        <dd>{s.owner_can_grant ? 'Yes' : 'No'}</dd>
        {s.review_due && (
          <>
            <dt>Review by</dt>
            <dd>{dayText(s.review_due)}</dd>
          </>
        )}
        {s.tags.length > 0 && (
          <>
            <dt>Tags</dt>
            <dd>{s.tags.join(', ')}</dd>
          </>
        )}
        {s.docs_url && (
          <>
            <dt>Documentation</dt>
            <dd>
              <a href={s.docs_url} target="_blank" rel="noreferrer">
                {s.docs_url}
              </a>
            </dd>
          </>
        )}
      </dl>
      {canEdit && <TestConnection slug={s.slug} canSignIn={s.auth_modes.includes('service')} />}
      <WhoHasAccess slug={s.slug} canRevoke={canEdit} ownerGrant={s.owner_can_grant} />
    </>
  )
}

/** Test connection (spec §8.1): a handshake per target, and optionally a sign-in with the service account. */
function TestConnection({ slug, canSignIn }: { slug: string; canSignIn: boolean }) {
  const [testing, setTesting] = useState(false)
  const [results, setResults] = useState<DataSourceProbe[]>()
  const [failed, setFailed] = useState(false)
  const run = (signIn: boolean) => {
    setTesting(true)
    setFailed(false)
    sendJSON<{ results: DataSourceProbe[] }>('POST', `/api/admin/data-sources/${slug}/test`, signIn ? { sign_in: true } : undefined).then(
      (r) => {
        setTesting(false)
        setResults(r.results)
      },
      () => {
        setTesting(false)
        setResults(undefined)
        setFailed(true)
      },
    )
  }
  return (
    <section className="probe" aria-labelledby="data-probe-title" data-tour="data-source-test">
      <div className="page__section-header">
        <h2 id="data-probe-title">Connection</h2>
        <div className="settings__actions">
          {canSignIn && (
            <Button loading={testing} onClick={() => run(true)}>
              Test and sign in
            </Button>
          )}
          <Button loading={testing} onClick={() => run(false)}>
            Test connection
          </Button>
        </div>
      </div>
      <div role="status">
        {failed && <p className="notice notice--error">Unable to run the test. Check your connection and try again.</p>}
        {results && results.length === 0 && <p className="notice">The source has nowhere to connect to yet.</p>}
        {results && results.length > 0 && (
          <ul className="rows" aria-label="Test results">
            {results.map((r, i) => (
              <li key={i}>
                <div className="rows__meta">
                  {r.skipped ? <StatusBadge tone="neutral">Skipped</StatusBadge> : r.ok ? <StatusBadge tone="info">Passed</StatusBadge> : <StatusBadge tone="danger">Failed</StatusBadge>}
                  <code>{r.target}</code>
                  <span>{r.check}</span>
                  {!r.skipped && <span>{r.latency_ms} ms</span>}
                </div>
                {r.detail && <p className="settings__help">{r.detail}</p>}
              </li>
            ))}
          </ul>
        )}
      </div>
    </section>
  )
}

/** How one person reaches a source: mode, sign-in, why, until when, where and how much. */
export function HolderMeta({ h }: { h: DataAccessHolder }) {
  return (
    <div className="rows__meta">
      <span>{h.mode === 'read_write' ? 'Read and write' : 'Read'}</span>
      <span>{authModeNames[h.auth_mode]}</span>
      <span>{viaText(h)}</span>
      {h.expires_at && <span>Until {day(new Date(h.expires_at))}</span>}
      <span>{h.igloos.length === 1 ? 'Attached to 1 igloo' : `Attached to ${h.igloos.length} igloos`}</span>
      <span>{h.last_credential_at ? `Last credential ${day(new Date(h.last_credential_at))}` : 'No credential yet'}</span>
      <span>30 days: {bytesText(h.bytes_30d)}</span>
    </div>
  )
}

/** Who has access (spec §8.1): everyone who may use the source now, how, and where it is attached. */
function WhoHasAccess({ slug, canRevoke, ownerGrant }: { slug: string; canRevoke: boolean; ownerGrant: boolean }) {
  const me = useOutletContext<Me>()
  const loaded = useLoad(() => getJSON<{ people: DataAccessHolder[] }>(`/api/data-sources/${encodeURIComponent(slug)}/access`).then((r) => r.people))
  const [revoking, setRevoking] = useState<DataAccessHolder>()
  const [granting, setGranting] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<ApiError>()
  const [askSignIn, setAskSignIn] = useState(false)
  const refused = (e: unknown) => {
    const failure = e instanceof ApiError ? e : new ApiError(0)
    if (failure.code === 'step_up_required') setAskSignIn(true)
    else setError(failure)
  }
  const revoke = (h: DataAccessHolder) => {
    setBusy(true)
    sendJSON('DELETE', `/api/data-sources/${encodeURIComponent(slug)}/grants/${h.grant_id}`).then(
      () => {
        setBusy(false)
        setRevoking(undefined)
        loaded.retry()
      },
      (e: unknown) => {
        setBusy(false)
        setRevoking(undefined)
        refused(e)
      },
    )
  }
  return (
    <section aria-labelledby="who-title" data-tour="data-source-access">
      <div className="page__section-header">
        <h2 id="who-title">Who has access</h2>
        {ownerGrant && (
          <Button onClick={() => setGranting(true)} data-tour="data-source-grant">
            Grant access
          </Button>
        )}
      </div>
      {error && (
        <p className="notice notice--error" role="alert">
          {error.detail || 'Unable to change access. Check your connection and try again.'}
        </p>
      )}
      {loaded.status === 'loading' && <Skeleton label="Loading who has access" lines={4} />}
      {loaded.status === 'error' &&
        (loaded.error.status === 404 ? (
          <ErrorState title="No such data source">It may have been deleted, or you are not one of its owners.</ErrorState>
        ) : (
          <ErrorState title="Unable to load who has access" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        ))}
      {loaded.status === 'ready' &&
        (loaded.data.length === 0 ? (
          <EmptyState title="Nobody can use it yet">A data access rule in a policy, an approved request or an owner’s grant gives people access.</EmptyState>
        ) : (
          <ul className="rows" aria-label="People with access">
            {loaded.data.map((h) => (
              <li key={`${h.person.id}-${h.grant_id ?? 'rule'}`} className="rows__split">
                <div>
                  <span className="rows__title">{h.person.name}</span>
                  <HolderMeta h={h} />
                </div>
                {h.grant_id && canRevoke && (
                  <Button onClick={() => setRevoking(h)} aria-label={`Revoke ${h.person.name}’s access`}>
                    Revoke
                  </Button>
                )}
              </li>
            ))}
          </ul>
        ))}
      {revoking && (
        <Dialog
          open
          onClose={() => setRevoking(undefined)}
          title={`Revoke ${revoking.person.name}’s access`}
          footer={
            <>
              <Button onClick={() => setRevoking(undefined)}>Cancel</Button>
              <Button variant="danger" loading={busy} onClick={() => revoke(revoking)}>
                Revoke access
              </Button>
            </>
          }
        >
          <p>It leaves their igloos at the next check, and they are told. Access a policy gives them stays.</p>
        </Dialog>
      )}
      {granting && (
        <GrantDialog
          slug={slug}
          me={me.id}
          onClose={() => setGranting(false)}
          onGranted={() => {
            setGranting(false)
            loaded.retry()
          }}
          refused={(e) => {
            setGranting(false)
            refused(e)
          }}
        />
      )}
      <StepUp open={askSignIn} onClose={() => setAskSignIn(false)} />
    </section>
  )
}

function GrantDialog({ slug, me, onClose, onGranted, refused }: { slug: string; me: string; onClose: () => void; onGranted: () => void; refused: (e: unknown) => void }) {
  const [person, setPerson] = useState<{ id: string; name: string }>()
  const [mode, setMode] = useState<'read' | 'read_write'>('read')
  const [days, setDays] = useState('30')
  const [reason, setReason] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string>()
  const grant = () => {
    if (!person) return setError('Choose the person to grant access to.')
    setBusy(true)
    sendJSON('POST', `/api/data-sources/${encodeURIComponent(slug)}/grants`, { user_id: person.id, mode, days: Number(days), reason: reason.trim() }).then(
      () => {
        setBusy(false)
        onGranted()
      },
      (e: unknown) => {
        setBusy(false)
        if (e instanceof ApiError && e.status === 422) setError(e.detail)
        else refused(e)
      },
    )
  }
  return (
    <Dialog
      open
      onClose={onClose}
      title="Grant access"
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" loading={busy} onClick={grant} data-tour="data-source-grant-save">
            Grant access
          </Button>
        </>
      }
    >
      {person ? (
        <p>
          To <strong>{person.name}</strong>{' '}
          <Button variant="ghost" onClick={() => setPerson(undefined)}>
            Change
          </Button>
        </p>
      ) : (
        <FindPerson
          label="Person"
          help="Not yourself. Search by name, email or login."
          tour="data-source-grant-person"
          onChoose={(p) => (p.id === me ? setError('You can’t grant access to yourself.') : setPerson({ id: p.id, name: p.name }))}
        />
      )}
      <Select label="Access" value={mode} onChange={(e) => setMode(e.target.value as 'read' | 'read_write')}>
        <option value="read">Read</option>
        <option value="read_write">Read and write</option>
      </Select>
      <TextField label="Days" type="number" inputMode="numeric" min={1} max={365} value={days} onChange={(e) => setDays(e.target.value)} help="From 1 to 365. The grant ends by itself." />
      <TextField label="Reason" value={reason} maxLength={500} onChange={(e) => setReason(e.target.value)} help="Kept in the audit log." required />
      {error && (
        <p className="field__error" role="alert">
          {error}
        </p>
      )}
    </Dialog>
  )
}
