import { useId, useState } from 'react'
import { Link, useLocation, useNavigate, useOutletContext, useParams } from 'react-router'
import { ApiError, getJSON, sendJSON, type CodeQualityHook, type CodeQualityProfile, type Me } from '../api/client'
import { Button, Checkbox, EmptyState, ErrorState, Skeleton, TextField } from '../components'
import { bodyOf, draftOf, keptDraft, sizeText, toggled, type CodeQualityDraft } from './codeQualityView'
import { idFrom } from './egressSetView'
import { ObjectTabs } from './History'
import { stepUp } from './roleDraft'
import './shell.css'
import { StepUp } from './StepUp'
import { useLoad } from './useLoad'

const manage = 'settings.manage'
const path = '/api/admin/code-quality-profiles'
type Loaded = { profiles: CodeQualityProfile[]; hooks: CodeQualityHook[] }
const back = (
  <Link to="/admin/code-quality" className="page__back">
    All code-quality profiles
  </Link>
)
const noAccess = <ErrorState title="You don’t have access to code-quality profiles">Reading them needs the policies.read permission.</ErrorState>
const advisory = 'Local checks are advisory: git commit --no-verify skips them. The CI templates run the same checks on pull requests, and that is the hard control.'

/** Admin → Code quality: the firm's lint and format checks on commit (spec §12.21). */
export function CodeQualityProfiles() {
  const me = useOutletContext<Me>()
  const loaded = useLoad(() => getJSON<Loaded>(path))
  return (
    <main className="page">
      <div className="page__section-header">
        <h1>Code-quality profiles</h1>
        {me.permissions.includes(manage) && (
          <Link to="/admin/code-quality/new" className="btn btn--primary" data-tour="code-quality-new">
            New profile
          </Link>
        )}
      </div>
      <p className="page__hint">A profile says which checks run when someone commits in an igloo, with the firm’s ruff and prettier settings. Policies choose the profile and whether it warns or blocks.</p>
      {me.permissions.includes('igloos.read_all') && (
        <p className="page__actions">
          <Link to="/admin/code-quality/report" className="btn btn--secondary" data-tour="code-quality-report-link">
            Blocked commits
          </Link>
        </p>
      )}
      {loaded.status === 'loading' && <Skeleton label="Loading code-quality profiles" lines={6} />}
      {loaded.status === 'error' &&
        (loaded.error.status === 403 ? (
          noAccess
        ) : (
          <ErrorState title="Unable to load code-quality profiles" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        ))}
      {loaded.status === 'ready' &&
        (loaded.data.profiles.length === 0 ? (
          <EmptyState title="No code-quality profiles">The firm default comes with Iglu. If it is missing, ask whoever runs Iglu to check the database migrations.</EmptyState>
        ) : (
          <ul className="rows" aria-label="Code-quality profiles" data-tour="code-quality-list">
            {loaded.data.profiles.map((p) => (
              <li key={p.id}>
                <div className="rows__title">
                  <Link to={`/admin/code-quality/${p.id}`}>{p.name}</Link>
                  <span className="rows__source">{p.id === 'firm' ? 'Firm default' : p.id}</span>
                </div>
                {p.description && <p className="settings__help">{p.description}</p>}
                <div className="rows__meta">
                  <span>{p.hooks.length === 1 ? '1 check' : `${p.hooks.length} checks`}</span>
                  {p.hooks.includes('check-added-large-files') && <span>Files over {sizeText(p.max_file_kb)} blocked</span>}
                </div>
              </li>
            ))}
          </ul>
        ))}
    </main>
  )
}

/** Admin → Code quality → one profile, or a new one. */
export function CodeQualityProfilePage() {
  const { id = 'new' } = useParams()
  return <ProfileView key={id} id={id} />
}

function ProfileView({ id }: { id: string }) {
  const loaded = useLoad(() => Promise.all([getJSON<Loaded>(path), id === 'new' ? Promise.resolve(undefined) : getJSON<CodeQualityProfile>(`${path}/${encodeURIComponent(id)}`)]))
  if (loaded.status !== 'ready') {
    return (
      <main className="page">
        {back}
        {loaded.status === 'loading' ? (
          <Skeleton label="Loading the code-quality profile" lines={8} />
        ) : loaded.error.status === 404 ? (
          <ErrorState title="No such code-quality profile">Check the address.</ErrorState>
        ) : loaded.error.status === 403 ? (
          noAccess
        ) : (
          <ErrorState title="Unable to load the code-quality profile" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        )}
      </main>
    )
  }
  return <ProfileEditor hooks={loaded.data[0].hooks} profile={loaded.data[1]} onSaved={loaded.retry} />
}

function ProfileEditor({ hooks, profile, onSaved }: { hooks: CodeQualityHook[]; profile?: CodeQualityProfile; onSaved: () => void }) {
  const me = useOutletContext<Me>()
  const navigate = useNavigate()
  const { pathname } = useLocation()
  const ruffId = useId()
  const prettierId = useId()
  const [kept] = useState(() => keptDraft(stepUp.take(sessionStorage, pathname)))
  const canEdit = me.permissions.includes(manage)
  const [draft, setDraft] = useState<CodeQualityDraft | undefined>(() => kept ?? (profile ? undefined : draftOf(undefined)))
  const [idTouched, setIdTouched] = useState(false)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<ApiError>()
  const [askSignIn, setAskSignIn] = useState(false)
  const order = hooks.map((h) => h.id)
  const save = () => {
    if (!draft) return
    setSaving(true)
    setError(undefined)
    const request = profile
      ? sendJSON<CodeQualityProfile>('PATCH', `${path}/${encodeURIComponent(profile.id)}`, { ...bodyOf(draft), version: profile.version })
      : sendJSON<CodeQualityProfile>('POST', path, { ...bodyOf(draft), id: draft.id })
    request.then(
      (saved) => {
        setSaving(false)
        if (!profile) return navigate(`/admin/code-quality/${saved.id}`, { replace: true })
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
  const edit = (patch: Partial<CodeQualityDraft>) => {
    if (draft) setDraft({ ...draft, ...patch })
    if (field) setError(undefined)
  }
  const failed = (name: string) => (field === name ? error?.detail : undefined)
  return (
    <main className="page">
      {back}
      <div className="page__section-header">
        <h1>{profile ? profile.name : 'New code-quality profile'}</h1>
        {profile && !draft && canEdit && (
          <Button variant="primary" onClick={() => setDraft(draftOf(profile))} data-tour="code-quality-edit">
            Edit
          </Button>
        )}
      </div>
      {profile && <ObjectTabs kind="code_quality_profile" id={profile.id} current="details" />}
      {kept && <p className="notice" role="status">You’re signed in again. Your changes are back: check them and save.</p>}
      {error?.code === 'change_proposed' && (
        <p className="notice" role="status">
          Sent for approval. It applies when a second person approves it. <Link to="/admin/changes">See change requests</Link>
        </p>
      )}
      {draft ? (
        <div className="page__form" data-tour="code-quality-form">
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
              help="Policies name the profile by it. It can’t be changed later."
              onChange={(e) => {
                setIdTouched(true)
                edit({ id: e.target.value })
              }}
              error={failed('id')}
              required
            />
          )}
          <TextField label="Description" value={draft.description} maxLength={500} help="Optional. Say who the profile is for." onChange={(e) => edit({ description: e.target.value })} error={failed('description')} />
          <p className="settings__help">The checks run in this order on the files being committed. In warn mode people see what failed; in enforce mode the commit stops until they fix it.</p>
          {failed('hooks') && (
            <p className="notice notice--error" role="alert">
              {failed('hooks')}
            </p>
          )}
          <fieldset className="checks" data-tour="code-quality-checks">
            <legend>Checks</legend>
            {hooks.map((h) => (
              <Checkbox key={h.id} label={h.name} note={`Fix: ${h.fix}`} checked={draft.hooks.includes(h.id)} onChange={(e) => edit({ hooks: toggled(order, draft.hooks, h.id, e.target.checked) })} />
            ))}
          </fieldset>
          {draft.hooks.includes('check-added-large-files') && (
            <TextField label="Largest file allowed (KB)" inputMode="numeric" value={draft.maxFileKB} help="5120 KB is 5 MB." onChange={(e) => edit({ maxFileKB: e.target.value })} error={failed('max_file_kb')} />
          )}
          <Area id={ruffId} label="ruff.toml" help="The firm’s ruff settings, as TOML. ruff reports a broken file in the igloo." value={draft.ruffTOML} onChange={(v) => edit({ ruffTOML: v })} error={failed('ruff_toml')} />
          <Area id={prettierId} label="Prettier config" help="A JSON object, as in .prettierrc." value={draft.prettierrc} onChange={(v) => edit({ prettierrc: v })} error={failed('prettierrc')} />
        </div>
      ) : (
        profile && (
          <>
            {profile.description && <p className="page__hint">{profile.description}</p>}
            <p className="rows__meta">
              <span className="rows__source">{profile.id}</span>
              <span>Version {profile.version}</span>
            </p>
            <section aria-label="Checks">
              <h2>Checks</h2>
              {profile.hooks.length === 0 ? (
                <p className="settings__help">No checks: commits are not checked.</p>
              ) : (
                <ol className="rows" aria-label="Checks in the order they run">
                  {hooks
                    .filter((h) => profile.hooks.includes(h.id))
                    .map((h) => (
                      <li key={h.id}>
                        <div className="rows__title">
                          {h.name}
                          {h.id === 'check-added-large-files' && <span className="rows__source">over {sizeText(profile.max_file_kb)}</span>}
                        </div>
                        <p className="settings__help">Fix: {h.fix}</p>
                      </li>
                    ))}
                </ol>
              )}
            </section>
            <section aria-label="ruff.toml">
              <h2>ruff.toml</h2>
              <figure className="filepreview">
                <pre tabIndex={0} aria-label="Content of ruff.toml">{profile.ruff_toml || '(empty: ruff’s defaults)'}</pre>
              </figure>
            </section>
            <section aria-label="Prettier config">
              <h2>Prettier config</h2>
              <figure className="filepreview">
                <pre tabIndex={0} aria-label="Content of Prettier config">{profile.prettierrc}</pre>
              </figure>
            </section>
            <section aria-label="What igloos run">
              <h2>What igloos run</h2>
              <p className="settings__help">The pre-commit config Iglu writes. Every check is a local hook using tools in the template, so nothing is downloaded.</p>
              <figure className="filepreview">
                <pre tabIndex={0} aria-label="Content of pre-commit config">{profile.pre_commit_config}</pre>
              </figure>
            </section>
          </>
        )
      )}
      <p className="settings__help">{advisory}</p>
      {error && !field && error.code !== 'change_proposed' && (
        <p className="notice notice--error" role="alert">
          {error.detail || 'Unable to save. Check your connection and try again.'}
        </p>
      )}
      {draft && (
        <div className="savebar" role="region" aria-label="Unsaved code-quality profile">
          <span>{profile ? 'Unsaved changes' : 'New profile, not saved'}</span>
          <Button onClick={() => (profile ? (setDraft(undefined), setError(undefined)) : navigate('/admin/code-quality'))}>{profile ? 'Discard' : 'Cancel'}</Button>
          <Button variant="primary" loading={saving} onClick={save} data-tour="code-quality-save">
            {profile ? 'Save profile' : 'Create profile'}
          </Button>
        </div>
      )}
      <StepUp open={askSignIn} onClose={() => setAskSignIn(false)} draft={draft} />
    </main>
  )
}

function Area({ id, label, help, value, onChange, error }: { id: string; label: string; help: string; value: string; onChange: (v: string) => void; error?: string }) {
  return (
    <div className="field">
      <label className="field__label" htmlFor={id}>
        {label}
      </label>
      <textarea
        id={id}
        className="field__input field__input--area field__input--pem"
        rows={8}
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
