import { Fragment, useId, useState } from 'react'
import { Link, useLocation, useNavigate, useOutletContext, useParams } from 'react-router'
import { ApiError, getJSON, sendJSON, type Me, type PackageEcosystem, type PackageFile, type PackageProfile, type PackageRegistry } from '../api/client'
import { Button, Dialog, EmptyState, ErrorState, Select, Skeleton, StatusBadge, TextField } from '../components'
import { idFrom } from './egressSetView'
import { bodyOf, draftOf, keptProfile, moved, optionDefs, shown, type OptionDef, type ProfileDraft } from './profileView'
import { ecosystems } from './registryView'
import { stepUp } from './roleDraft'
import './shell.css'
import { StepUp } from './StepUp'
import { useLoad } from './useLoad'
import { ObjectTabs } from './History'

const manage = 'catalog.registries.manage'
const plural = new Intl.PluralRules('en')
const counted = (n: number, one: string, other: string) => `${n} ${plural.select(n) === 'one' ? one : other}`
const used = (p: PackageProfile) => ecosystems.filter((e) => (p.entries[e.id] ?? []).length > 0)
const back = (
  <Link to="/admin/package-profiles" className="page__back">
    All registry profiles
  </Link>
)
const noAccess = <ErrorState title="You don’t have access to registry profiles">Reading them needs the policies.read permission.</ErrorState>

/** Admin → Registry profiles: which registries each package manager uses in an igloo (spec §9.2). */
export function PackageProfiles() {
  const me = useOutletContext<Me>()
  const loaded = useLoad(() => getJSON<{ profiles: PackageProfile[] }>('/api/admin/package-profiles'))
  return (
    <main className="page">
      <div className="page__section-header">
        <h1>Registry profiles</h1>
        {me.permissions.includes(manage) && (
          <Link to="/admin/package-profiles/new" className="btn btn--primary" data-tour="profiles-new">
            New profile
          </Link>
        )}
      </div>
      <p className="page__hint">A profile says which registries pip, npm and the other package managers use in an igloo. Policies give profiles, and people pick among theirs when they make an igloo.</p>
      {loaded.status === 'loading' && <Skeleton label="Loading registry profiles" lines={6} />}
      {loaded.status === 'error' &&
        (loaded.error.status === 403 ? (
          noAccess
        ) : (
          <ErrorState title="Unable to load registry profiles" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        ))}
      {loaded.status === 'ready' &&
        (loaded.data.profiles.length === 0 ? (
          <EmptyState title="No registry profiles yet">Add your package registries first, then create a profile that points each package manager at them.</EmptyState>
        ) : (
          <ul className="rows" aria-label="Registry profiles" data-tour="profiles-list">
            {loaded.data.profiles.map((p) => (
              <li key={p.id}>
                <div className="rows__title">
                  <Link to={`/admin/package-profiles/${p.id}`}>{p.name}</Link>
                  <span className="rows__source">{p.id}</span>
                </div>
                {p.description && <p className="settings__help">{p.description}</p>}
                <div className="rows__meta">
                  <span>
                    {used(p)
                      .map((e) => e.id)
                      .join(', ')}
                  </span>
                  <span>{counted(Object.values(p.entries).flat().length, 'registry', 'registries')}</span>
                </div>
              </li>
            ))}
          </ul>
        ))}
    </main>
  )
}

/** Admin → Registry profiles → one profile, or a new one. */
export function PackageProfilePage() {
  const { id = 'new' } = useParams()
  return <ProfileView key={id} id={id} />
}

function ProfileView({ id }: { id: string }) {
  const loaded = useLoad(() =>
    Promise.all([
      id === 'new' ? Promise.resolve(undefined) : getJSON<PackageProfile>(`/api/admin/package-profiles/${id}`),
      getJSON<{ registries: PackageRegistry[] }>('/api/admin/package-registries'),
    ]),
  )
  if (loaded.status !== 'ready') {
    return (
      <main className="page">
        {back}
        {loaded.status === 'loading' ? (
          <Skeleton label="Loading the registry profile" lines={8} />
        ) : loaded.error.status === 404 ? (
          <ErrorState title="No such registry profile">It may have been deleted.</ErrorState>
        ) : loaded.error.status === 403 ? (
          noAccess
        ) : (
          <ErrorState title="Unable to load the registry profile" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        )}
      </main>
    )
  }
  return <ProfileEditor profile={loaded.data[0]} registries={loaded.data[1].registries} onSaved={loaded.retry} />
}

function ProfileEditor({ profile, registries, onSaved }: { profile?: PackageProfile; registries: PackageRegistry[]; onSaved: () => void }) {
  const me = useOutletContext<Me>()
  const navigate = useNavigate()
  const { pathname } = useLocation()
  const [kept] = useState(() => keptProfile(stepUp.take(sessionStorage, pathname)))
  const canEdit = me.permissions.includes(manage)
  const [draft, setDraft] = useState<ProfileDraft | undefined>(() => kept ?? (profile ? undefined : draftOf(undefined)))
  const [idTouched, setIdTouched] = useState(false)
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
    const request = profile
      ? sendJSON<PackageProfile>('PUT', `/api/admin/package-profiles/${profile.id}`, { ...bodyOf(draft), version: profile.version })
      : sendJSON<PackageProfile>('POST', '/api/admin/package-profiles', { ...bodyOf(draft), id: draft.id })
    request.then(
      (saved) => {
        setSaving(false)
        if (!profile) return navigate(`/admin/package-profiles/${saved.id}`, { replace: true })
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
    if (!profile) return
    setSaving(true)
    sendJSON('DELETE', `/api/admin/package-profiles/${profile.id}`).then(
      () => navigate('/admin/package-profiles'),
      (e: unknown) => {
        setSaving(false)
        setDeleting(false)
        refused(e)
      },
    )
  }
  const field = typeof error?.details.field === 'string' ? error.details.field : ''
  const edit = (patch: Partial<ProfileDraft>) => {
    if (draft) setDraft({ ...draft, ...patch })
    if (field && field in patch) setError(undefined)
  }
  const failed = (name: string) => (field === name ? error?.detail : undefined)
  const nameOf = (id: string) => registries.find((r) => r.id === id)?.name ?? id
  return (
    <main className="page">
      {back}
      <div className="page__section-header">
        <h1>{profile ? profile.name : 'New registry profile'}</h1>
        {profile && !draft && canEdit && (
          <div className="settings__actions">
            <Button onClick={() => setDeleting(true)}>Delete</Button>
            <Button variant="primary" onClick={() => setDraft(draftOf(profile))} data-tour="profile-edit">
              Edit
            </Button>
          </div>
        )}
      </div>
      {profile && <ObjectTabs kind="package_profile" id={profile.id} current="details" />}
      {kept && <p className="notice" role="status">You’re signed in again. Your changes are back: check them and save.</p>}
      {draft ? (
        <div className="page__form" data-tour="profile-form">
          <TextField
            label="Name"
            value={draft.name}
            maxLength={100}
            onChange={(e) => edit({ name: e.target.value, id: profile || idTouched ? draft.id : idFrom(e.target.value) })}
            error={failed('name')}
            required
          />
          {!profile && (
            <TextField
              label="ID"
              value={draft.id}
              maxLength={64}
              spellCheck={false}
              help="Policies and igloos name the profile by it. It can’t be changed later."
              onChange={(e) => {
                setIdTouched(true)
                edit({ id: e.target.value })
              }}
              error={failed('id')}
              required
            />
          )}
          <TextField label="Description" value={draft.description} maxLength={500} help="Optional. Say who the profile is for." onChange={(e) => edit({ description: e.target.value })} error={failed('description')} />
          {(failed('entries') ?? failed('options')) && (
            <p className="notice notice--error" role="alert">
              {failed('entries') ?? failed('options')}
            </p>
          )}
          {registries.length === 0 && <EmptyState title="No package registries yet">A profile points package managers at registries. Add a registry first.</EmptyState>}
          {ecosystems
            .filter((e) => registries.some((r) => r.ecosystem === e.id) || (draft.entries[e.id] ?? []).length > 0)
            .map((e) => (
              <EcosystemSection
                key={e.id}
                id={e.id}
                label={e.label}
                chosen={draft.entries[e.id] ?? []}
                options={draft.options[e.id] ?? {}}
                registries={registries.filter((r) => r.ecosystem === e.id)}
                nameOf={nameOf}
                onEntries={(ids) => edit({ entries: { ...draft.entries, [e.id]: ids } })}
                onOption={(key, value) => edit({ options: { ...draft.options, [e.id]: { ...draft.options[e.id], [key]: value } } })}
              />
            ))}
        </div>
      ) : (
        profile && (
          <>
            {profile.description && <p className="page__hint">{profile.description}</p>}
            <p className="rows__meta">
              <span className="rows__source">{profile.id}</span>
              <span>Version {profile.version}</span>
            </p>
            {used(profile).map((e) => (
              <section key={e.id} aria-label={e.label}>
                <h2>{e.label}</h2>
                <ol className="rows" aria-label={`${e.label} registries`}>
                  {profile.entries[e.id].map((id, i) => {
                    const r = registries.find((x) => x.id === id)
                    return (
                      <li key={id}>
                        <div className="rows__title">
                          <Link to={`/admin/package-registries/${id}`}>{nameOf(id)}</Link>
                          <span className="rows__source">{i === 0 ? 'Primary' : 'Extra'}</span>
                          {r && !r.enabled && <StatusBadge tone="neutral">Disabled</StatusBadge>}
                        </div>
                        {r && <code className="rows__wrap">{r.url}</code>}
                      </li>
                    )
                  })}
                </ol>
                {profile.options[e.id] && (
                  <dl className="facts">
                    {(optionDefs[e.id] ?? [])
                      .filter((d) => d.key in profile.options[e.id])
                      .map((d) => (
                        <Fragment key={d.key}>
                          <dt>{d.label}</dt>
                          <dd>{d.kind === 'key' ? 'Set. The key is among the files below.' : shown(profile.options[e.id][d.key])}</dd>
                        </Fragment>
                      ))}
                  </dl>
                )}
              </section>
            ))}
            <Files id={profile.id} />
          </>
        )
      )}
      {error && !field && (
        <p className="notice notice--error" role="alert">
          {error.detail || 'Unable to save. Check your connection and try again.'}
        </p>
      )}
      {draft && (
        <div className="savebar" role="region" aria-label="Unsaved registry profile">
          <span>{profile ? 'Unsaved changes' : 'New profile, not saved'}</span>
          <Button onClick={() => (profile ? (setDraft(undefined), setError(undefined)) : navigate('/admin/package-profiles'))}>{profile ? 'Discard' : 'Cancel'}</Button>
          <Button variant="primary" loading={saving} onClick={save} data-tour="profile-save">
            {profile ? 'Save profile' : 'Create profile'}
          </Button>
        </div>
      )}
      {deleting && profile && (
        <Dialog
          open
          onClose={() => setDeleting(false)}
          title={`Delete ${profile.name}`}
          footer={
            <>
              <Button onClick={() => setDeleting(false)}>Cancel</Button>
              <Button variant="danger" loading={saving} onClick={remove}>
                Delete profile
              </Button>
            </>
          }
        >
          <p>Iglu refuses while a policy or an igloo still names it. This cannot be undone.</p>
        </Dialog>
      )}
      <StepUp open={askSignIn} onClose={() => setAskSignIn(false)} draft={draft} />
    </main>
  )
}

/** One package manager in the form: its registries in order, then its options once it has a registry. */
function EcosystemSection(props: {
  id: PackageEcosystem
  label: string
  chosen: string[]
  options: Record<string, string>
  registries: PackageRegistry[]
  nameOf: (id: string) => string
  onEntries: (ids: string[]) => void
  onOption: (key: string, value: string) => void
}) {
  const { id, label, chosen, options, registries, nameOf, onEntries, onOption } = props
  const left = registries.filter((r) => !chosen.includes(r.id))
  return (
    <section aria-label={label} data-tour={`profile-${id}`}>
      <h2>{label}</h2>
      {chosen.length > 0 && (
        <ol className="rows" aria-label={`${label} registries`}>
          {chosen.map((rid, i) => (
            <li key={rid} className="rows__split">
              <div>
                <span>{nameOf(rid)}</span>
                <span className="rows__source">{i === 0 ? 'Primary' : 'Extra'}</span>
              </div>
              <div className="settings__actions">
                {i > 0 && <Button onClick={() => onEntries(moved(chosen, i, -1))} aria-label={`Move ${nameOf(rid)} up`}>Move up</Button>}
                <Button onClick={() => onEntries(chosen.filter((x) => x !== rid))} aria-label={`Remove ${nameOf(rid)} from ${label}`}>
                  Remove
                </Button>
              </div>
            </li>
          ))}
        </ol>
      )}
      {left.length > 0 && (
        <Select
          label={chosen.length === 0 ? `Registry for ${label}` : `Extra registry for ${label}`}
          value=""
          onChange={(e) => e.target.value && onEntries([...chosen, e.target.value])}
          help={chosen.length === 0 ? 'Leave unset to keep this package manager as the template has it.' : 'Tried after the ones above.'}
        >
          <option value="">Choose a registry</option>
          {left.map((r) => (
            <option key={r.id} value={r.id}>
              {r.enabled ? r.name : `${r.name} (disabled)`}
            </option>
          ))}
        </Select>
      )}
      {chosen.length > 0 && (optionDefs[id] ?? []).map((def) => <Option key={def.key} def={def} value={options[def.key] ?? ''} onChange={(v) => onOption(def.key, v)} />)}
    </section>
  )
}

function Option({ def, value, onChange }: { def: OptionDef; value: string; onChange: (v: string) => void }) {
  const areaId = useId()
  const label = def.label
  if (def.kind === 'bool')
    return (
      <Select label={label} value={value} onChange={(e) => onChange(e.target.value)} help={def.help}>
        <option value="">Tool default</option>
        <option value="true">Yes</option>
        <option value="false">No</option>
      </Select>
    )
  if (def.kind === 'list' || def.kind === 'map' || def.kind === 'key')
    return (
      <div className="field">
        <label className="field__label" htmlFor={areaId}>
          {label}
        </label>
        <textarea
          id={areaId}
          className={def.kind === 'key' ? 'field__input field__input--area field__input--pem' : 'field__input field__input--area'}
          rows={def.kind === 'key' ? 8 : 3}
          value={value}
          onChange={(e) => onChange(e.target.value)}
          aria-describedby={`${areaId}-note`}
          spellCheck={false}
          maxLength={def.kind === 'key' ? 65536 : 5000}
        />
        <p id={`${areaId}-note`} className="field__help">
          {def.help}
        </p>
      </div>
    )
  return <TextField label={label} value={value} inputMode={def.kind === 'int' ? 'numeric' : undefined} maxLength={500} spellCheck={false} help={def.help} onChange={(e) => onChange(e.target.value)} />
}

/** Exactly the files an igloo with this profile gets (spec §9.2 admin preview). */
function Files({ id }: { id: string }) {
  const loaded = useLoad(() => getJSON<{ files: PackageFile[] }>(`/api/admin/package-profiles/${id}/files`))
  return (
    <section aria-label="Files this profile writes" data-tour="profile-files">
      <h2>Files this profile writes</h2>
      <p className="page__hint">Exactly what an igloo with only this profile gets. Credentials are never in these files.</p>
      {loaded.status === 'loading' && <Skeleton label="Loading the files" lines={6} />}
      {loaded.status === 'error' && (
        <ErrorState title="Unable to load the files" onRetry={loaded.retry}>
          Check your connection and try again.
        </ErrorState>
      )}
      {loaded.status === 'ready' &&
        (loaded.data.files.length === 0 ? (
          <EmptyState title="No files">Every registry in this profile is disabled, so igloos get no files from it.</EmptyState>
        ) : (
          loaded.data.files.map((f) => (
            <figure key={f.path} className="filepreview">
              <figcaption>
                <code>{f.path}</code>
              </figcaption>
              <pre tabIndex={0} aria-label={`Content of ${f.path}`}>
                {f.content}
              </pre>
            </figure>
          ))
        ))}
    </section>
  )
}
