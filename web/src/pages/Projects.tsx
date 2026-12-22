import { useEffect, useId, useState, type FormEvent } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import { ApiError, getJSON, sendJSON } from '../api/client'
import type { components } from '../api/schema'
import { Button, Dialog, EmptyState, ErrorState, Select, Skeleton, TextField, StatusBadge } from '../components'
import { NewIgloo } from './NewIgloo'
import { PersonPicker } from './PersonPicker'
import { activityText, newProjectBody, setupSummary, stepText, type Project, type ProjectChoices, type ProjectDetail, type ProjectDraft, type RepoRef, starterFits } from './projectView'
import './shell.css'
import { useLoad } from './useLoad'

type NamePreview = components['schemas']['NamePreview']
type Repo = components['schemas']['Repo']

const when = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium' }).format
/** People to share a project with (spec §10.1): two letters of a name first. */
const findPeople = (q: string) =>
  q.trim().length < 2 ? Promise.resolve([]) : getJSON<{ people: { id: string; name: string }[] }>(`/api/projects/people?q=${encodeURIComponent(q.trim())}`).then((r) => r.people)
type AccessWarning = components['schemas']['ProjectAccessWarning']
const providerName = (p: string) => (p === 'azure_devops' ? 'Azure DevOps' : 'GitHub')
const back = (
  <Link to="/projects" className="page__back">
    All projects
  </Link>
)

/** Projects (spec §10.1): the person's projects and those shared with them. */
export function Projects() {
  const loaded = useLoad(() => Promise.all([getJSON<{ projects: Project[] }>('/api/projects'), getJSON<ProjectChoices>('/api/projects/choices')]))
  const choices = loaded.status === 'ready' ? loaded.data[1] : undefined
  const newButton = choices?.enabled && (
    <Link to="/projects/new" className="btn btn--primary" data-tour="project-new">
      New project
    </Link>
  )
  return (
    <main className="page">
      <div className="page__section-header">
        <h1>Projects</h1>
        {loaded.status === 'ready' && loaded.data[0].projects.length > 0 && newButton}
      </div>
      <p className="page__hint">A project keeps a piece of work’s repositories, igloos and sites together, and who works on it.</p>
      {loaded.status === 'loading' && <Skeleton label="Loading your projects" lines={5} />}
      {loaded.status === 'error' && (
        <ErrorState title="Unable to load your projects" onRetry={loaded.retry}>
          Check your connection and try again.
        </ErrorState>
      )}
      {loaded.status === 'ready' &&
        (loaded.data[0].projects.length === 0 ? (
          <EmptyState title="No projects yet" action={newButton || undefined}>
            {choices?.enabled ? 'Make one to keep a repository and its igloos together.' : 'Your policies don’t let you make projects. A collaborator can add you to theirs.'}
          </EmptyState>
        ) : (
          <ul className="rows" aria-label="Projects" data-tour="project-list">
            {loaded.data[0].projects.map((p) => (
              <li key={p.id}>
                <div className="rows__title">
                  <Link to={`/projects/${p.id}`}>{p.name}</Link>
                  {p.archived_at && <span className="rows__source">Archived</span>}
                </div>
                {p.description && <p className="settings__help">{p.description}</p>}
                <div className="rows__meta">
                  <span>{p.repo_count === 1 ? '1 repository' : `${p.repo_count} repositories`}</span>
                  <span>{p.igloo_count === 1 ? '1 igloo' : `${p.igloo_count} igloos`}</span>
                  {!p.mine && <span>Owned by {p.owner.name}</span>}
                </div>
              </li>
            ))}
          </ul>
        ))}
    </main>
  )
}

/** One project: its repositories, setup steps, igloos, sites, collaborators and activity. */
export function ProjectPage() {
  const { id = '' } = useParams()
  const [project, setProject] = useState<ProjectDetail>()
  const loaded = useLoad(() => getJSON<ProjectDetail>(`/api/projects/${encodeURIComponent(id)}`).then(setProject))
  if (!project) {
    return (
      <main className="page">
        {back}
        {loaded.status === 'error' ? (
          loaded.error.status === 404 ? (
            <ErrorState title="No such project">It may have been removed, or you are not one of its collaborators.</ErrorState>
          ) : (
            <ErrorState title="Unable to load the project" onRetry={loaded.retry}>
              Check your connection and try again.
            </ErrorState>
          )
        ) : (
          <Skeleton label="Loading the project" lines={8} />
        )}
      </main>
    )
  }
  return <ProjectView project={project} onChanged={setProject} onReload={loaded.retry} />
}

function ProjectView({ project: p, onChanged, onReload }: { project: ProjectDetail; onChanged: (p: ProjectDetail) => void; onReload: () => void }) {
  const [problem, setProblem] = useState('')
  const [busy, setBusy] = useState('')
  const [making, setMaking] = useState(false)
  const [archiving, setArchiving] = useState(false)
  const base = `/api/projects/${p.id}`
  const run = (what: string, request: Promise<ProjectDetail>) => {
    setBusy(what)
    setProblem('')
    request.then(
      (r) => {
        setBusy('')
        onChanged(r)
      },
      (e: unknown) => {
        setBusy('')
        setProblem((e instanceof ApiError && e.detail) || 'Unable to save. Check your connection and try again.')
      },
    )
  }
  const summary = p.setup && setupSummary(p.setup)
  return (
    <main className="page">
      {back}
      <div className="page__section-header">
        <h1>{p.name}</h1>
        {p.crossing && (
          <span data-tour="project-crossing" title={`${p.crossing.barrier.name}: ${p.crossing.reason}`}>
            <StatusBadge tone="info">{`Wall crossing until ${new Date(p.crossing.expires_at ?? '').toLocaleDateString()}`}</StatusBadge>
          </span>
        )}
        {!p.archived_at && (
          <Button variant="primary" icon="plus" onClick={() => setMaking(true)} data-tour="project-new-igloo">
            New igloo for this project
          </Button>
        )}
      </div>
      {p.description && <p className="page__hint">{p.description}</p>}
      <p className="rows__meta">
        <span>Owned by {p.owner.name}</span>
        {p.group && <span>For {p.group.name}</span>}
        <span>Made {when(new Date(p.created_at))}</span>
        {p.archived_at && <span>Archived {when(new Date(p.archived_at))}</span>}
      </p>
      {problem && (
        <p className="notice notice--error" role="alert">
          {problem}
        </p>
      )}
      {p.setup && summary && (
        <section aria-label="New repository" data-tour="project-setup">
          <h2>New repository</h2>
          <p className={summary.tone === 'error' ? 'notice notice--error' : 'notice'} role={summary.tone === 'error' ? 'alert' : 'status'}>
            {summary.text}
          </p>
          <dl className="facts">
            <dt>Repository</dt>
            <dd>
              {p.setup.full_name} on {providerName(p.setup.provider)}, {p.setup.visibility}, branch {p.setup.default_branch}
            </dd>
            <dt>Created</dt>
            <dd>{stepText(p.setup.repo_step)}</dd>
            <dt>Team added</dt>
            <dd>{stepText(p.setup.team_step)}</dd>
            <dt>Starter committed</dt>
            <dd>{stepText(p.setup.commit_step)}</dd>
          </dl>
          {summary.retry && p.can_manage && (
            <Button loading={busy === 'retry'} onClick={() => run('retry', sendJSON<ProjectDetail>('POST', `${base}/retry`))} data-tour="project-retry">
              Retry
            </Button>
          )}
        </section>
      )}
      <Repos project={p} busy={busy} run={run} />
      <section aria-label="Igloos">
        <h2>Igloos</h2>
        {p.igloos.length === 0 ? (
          <p className="settings__help">No igloos yet. Make one for this project to work on its repositories.</p>
        ) : (
          <ul className="rows" aria-label="Igloos of this project" data-tour="project-igloos">
            {p.igloos.map((i) => (
              <li key={i.id}>
                <div className="rows__title">
                  <Link to={`/igloos/${i.id}`}>{i.name}</Link>
                  <span className="rows__source">{i.status}</span>
                </div>
                <div className="rows__meta">
                  <span>{i.owner.name}</span>
                </div>
              </li>
            ))}
          </ul>
        )}
      </section>
      {p.sites.length > 0 && (
        <section aria-label="Sites">
          <h2>Sites</h2>
          <ul className="rows" aria-label="Sites of this project">
            {p.sites.map((s) => (
              <li key={s.id}>
                <Link to={`/sites/${s.id}`}>{s.name}</Link>
              </li>
            ))}
          </ul>
        </section>
      )}
      <Members project={p} busy={busy} run={run} />
      <section aria-label="Activity">
        <h2>Activity</h2>
        {p.activity.length === 0 ? (
          <p className="settings__help">Nothing yet.</p>
        ) : (
          <ul className="rows" aria-label="Latest changes" data-tour="project-activity">
            {p.activity.map((a, n) => (
              <li key={n}>
                <div className="rows__meta">
                  <span>{when(new Date(a.at))}</span>
                  <span>{a.actor}</span>
                  <span>{activityText(a.action)}</span>
                </div>
              </li>
            ))}
          </ul>
        )}
      </section>
      {p.can_manage && !p.archived_at && (
        <p className="page__actions">
          <Button variant="danger" onClick={() => setArchiving(true)} data-tour="project-archive">
            Archive project
          </Button>
        </p>
      )}
      <Dialog
        open={archiving}
        onClose={() => setArchiving(false)}
        title={`Archive ${p.name}?`}
        footer={
          <>
            <Button onClick={() => setArchiving(false)}>Cancel</Button>
            <Button
              variant="danger"
              loading={busy === 'archive'}
              onClick={() => {
                setArchiving(false)
                run('archive', sendJSON<ProjectDetail>('POST', `${base}/archive`))
              }}
            >
              Archive project
            </Button>
          </>
        }
      >
        <p>The project leaves your list of open projects. Its repositories stay at their provider and its igloos keep running.</p>
      </Dialog>
      {making && (
        <NewIgloo
          project={{
            id: p.id,
            name: p.name,
            repos: p.repos.map((r) => ({
              provider: r.provider,
              full_name: r.full_name,
            })),
          }}
          onClose={() => setMaking(false)}
          onCreated={() => {
            setMaking(false)
            onReload()
          }}
        />
      )}
    </main>
  )
}

type Part = {
  project: ProjectDetail
  busy: string
  run: (what: string, r: Promise<ProjectDetail>) => void
}

function Repos({ project: p, busy, run }: Part) {
  const [adding, setAdding] = useState(false)
  const [provider, setProvider] = useState<RepoRef['provider']>('github')
  const [fullName, setFullName] = useState('')
  const base = `/api/projects/${p.id}/repos`
  const add = (e: FormEvent) => {
    e.preventDefault()
    run(
      'add',
      sendJSON<ProjectDetail>('POST', base, {
        provider,
        full_name: fullName.trim(),
      }),
    )
    setFullName('')
    setAdding(false)
  }
  return (
    <section aria-label="Repositories">
      <div className="page__section-header">
        <h2>Repositories</h2>
        {p.can_manage && !adding && (
          <Button onClick={() => setAdding(true)} data-tour="project-add-repo">
            Add repository
          </Button>
        )}
      </div>
      {adding && (
        <form className="page__form" onSubmit={add} aria-label="Add a repository">
          <Select label="Provider" value={provider} onChange={(e) => setProvider(e.target.value as RepoRef['provider'])}>
            <option value="github">GitHub</option>
            <option value="azure_devops">Azure DevOps</option>
          </Select>
          <TextField
            label="Repository"
            placeholder={provider === 'github' ? 'firm/risk-lab' : 'firm/QuantResearch/risk-lab'}
            value={fullName}
            spellCheck={false}
            onChange={(e) => setFullName(e.target.value)}
            required
          />
          <p className="page__actions">
            <Button onClick={() => setAdding(false)}>Cancel</Button>
            <Button variant="primary" type="submit" loading={busy === 'add'} disabled={!fullName.trim()}>
              Add repository
            </Button>
          </p>
        </form>
      )}
      {p.repos.length === 0 ? (
        <p className="settings__help">No repositories yet.</p>
      ) : (
        <ul className="rows" aria-label="Repositories of this project" data-tour="project-repos">
          {p.repos.map((r) => (
            <li key={r.provider + r.full_name} className="rows__split">
              <div className="rows__title">
                <a href={r.web_url} target="_blank" rel="noreferrer" className="rows__long">
                  {r.full_name}
                </a>
                <span className="rows__source">{providerName(r.provider)}</span>
                {r.created && <span className="rows__source">Made by Iglu</span>}
              </div>
              {p.can_manage && (
                <Button
                  variant="ghost"
                  loading={busy === 'remove ' + r.full_name}
                  aria-label={`Remove ${r.full_name}`}
                  onClick={() => run('remove ' + r.full_name, sendJSON<ProjectDetail>('DELETE', `${base}?provider=${r.provider}&full_name=${encodeURIComponent(r.full_name)}`))}
                >
                  Remove
                </Button>
              )}
            </li>
          ))}
        </ul>
      )}
    </section>
  )
}

function Members({ project: p, busy, run }: Part) {
  const [adding, setAdding] = useState('')
  const [warnings, setWarnings] = useState<AccessWarning[]>([])
  const save = (ids: string[]) =>
    run(
      'members',
      sendJSON<ProjectDetail & { warnings: AccessWarning[] }>('PUT', `/api/projects/${p.id}/members`, { members: ids }).then((r) => {
        setWarnings(r.warnings)
        return r
      }),
    )
  return (
    <section aria-label="Collaborators">
      <h2>Collaborators</h2>
      <p className="settings__help">Collaborators see the project and can make igloos for it. Access to each repository is still decided by its provider.</p>
      {warnings.map((w) => (
        <p key={`${w.member.id} ${w.repo}`} className="notice" role="status">
          {w.message}
        </p>
      ))}
      {p.members.length === 0 ? (
        <p className="settings__help">Only {p.owner.name} so far.</p>
      ) : (
        <ul className="rows" aria-label="Collaborators" data-tour="project-members">
          {p.members.map((m) => (
            <li key={m.id} className="rows__split">
              <div className="rows__title">{m.name}</div>
              {p.can_share && (
                <Button variant="ghost" loading={busy === 'members'} aria-label={`Remove ${m.name}`} onClick={() => save(p.members.filter((o) => o.id !== m.id).map((o) => o.id))}>
                  Remove
                </Button>
              )}
            </li>
          ))}
        </ul>
      )}
      {p.can_share && (
        <div className="page__form" data-tour="project-add-member">
          <PersonPicker label="Add a collaborator" value={adding} onChange={setAdding} find={findPeople} />
          <Button
            disabled={!adding || p.members.some((m) => m.id === adding)}
            loading={busy === 'members'}
            onClick={() => {
              save([...p.members.map((m) => m.id), adding])
              setAdding('')
            }}
          >
            Add collaborator
          </Button>
        </div>
      )}
    </section>
  )
}

const emptyDraft: ProjectDraft = {
  name: '',
  description: '',
  from: 'new',
  location: '',
  rule: '',
  name_edit: '',
  template: '',
  visibility: '',
  repos: [],
}

/** New project (spec §10.1): start from a new repository, existing ones, or nothing. */
export function NewProject() {
  const loaded = useLoad(() => getJSON<ProjectChoices>('/api/projects/choices'))
  if (loaded.status !== 'ready') {
    return (
      <main className="page">
        {back}
        <h1>New project</h1>
        {loaded.status === 'loading' ? (
          <Skeleton label="Loading what you may choose" lines={6} />
        ) : (
          <ErrorState title="Unable to load what you may choose" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        )}
      </main>
    )
  }
  if (!loaded.data.enabled) {
    return (
      <main className="page">
        {back}
        <h1>New project</h1>
        <EmptyState title="Projects are not available to you">Your policies don’t let you make projects. Ask whoever looks after your group’s policies.</EmptyState>
      </main>
    )
  }
  return <ProjectForm choices={loaded.data} />
}

function ProjectForm({ choices }: { choices: ProjectChoices }) {
  const navigate = useNavigate()
  const formId = useId()
  const canCreate = choices.create_repos && choices.locations.length > 0 && choices.naming_rules.length > 0
  const [d, setD] = useState<ProjectDraft>({
    ...emptyDraft,
    from: canCreate ? 'new' : 'existing',
    location: choices.locations[0]?.id ?? '',
    rule: choices.naming_rules[0]?.id ?? '',
  })
  const [preview, setPreview] = useState<NamePreview>()
  const [problem, setProblem] = useState<{
    field?: string
    text: string
    suggestion?: string
  }>()
  const [sending, setSending] = useState(false)
  const edit = (patch: Partial<ProjectDraft>) => {
    setD({ ...d, ...patch })
    setProblem(undefined)
  }
  const location = choices.locations.find((l) => l.id === d.location)
  const rule = choices.naming_rules.find((r) => r.id === d.rule)
  const starters = choices.templates.filter((t) => starterFits(t, location?.provider))
  const visibilities = (location?.allowed_visibilities ?? ['private']).filter((v) => v === 'private' || choices.allowed_visibility === 'internal')

  // The live name preview (spec §10.1): rendered and checked at the provider a moment after the last change.
  useEffect(() => {
    if (d.from !== 'new' || !d.name.trim() || !d.location) return setPreview(undefined)
    const timer = setTimeout(() => {
      sendJSON<NamePreview>('POST', '/api/naming/preview', {
        rule: d.rule || undefined,
        project: d.name.trim(),
        location: d.location,
        edited: d.name_edit.trim() || undefined,
      }).then(setPreview, () => setPreview(undefined))
    }, 300)
    return () => clearTimeout(timer)
  }, [d.from, d.name, d.location, d.rule, d.name_edit])

  const submit = (e: FormEvent) => {
    e.preventDefault()
    setSending(true)
    setProblem(undefined)
    sendJSON<ProjectDetail>('POST', '/api/projects', newProjectBody(d)).then(
      (p) => navigate(`/projects/${p.id}`),
      (err: unknown) => {
        setSending(false)
        const { code, detail, details } = err instanceof ApiError ? err : new ApiError(0)
        if (code === 'name_taken')
          return setProblem({
            field: 'repo_name',
            text: detail,
            suggestion: typeof details.suggestion === 'string' ? details.suggestion : undefined,
          })
        setProblem({
          field: typeof details.field === 'string' ? details.field : undefined,
          text: detail || 'Unable to make the project. Check your connection and try again.',
        })
      },
    )
  }
  const failed = (field: string) => (problem?.field === field ? problem.text : undefined)
  return (
    <main className="page">
      {back}
      <h1>New project</h1>
      <form id={formId} className="page__form" onSubmit={submit} noValidate data-tour="project-form">
        <TextField label="Name" value={d.name} maxLength={100} onChange={(e) => edit({ name: e.target.value, ...(rule?.user_editable !== 'editable_within_rules' && { name_edit: '' }) })} error={failed('name')} required />
        <TextField label="Description" value={d.description} maxLength={500} help="Optional. Say what the work is." onChange={(e) => edit({ description: e.target.value })} />
        <fieldset className="checks" data-tour="project-start-from">
          <legend>Start from</legend>
          {canCreate && (
            <Choice
              name={formId}
              checked={d.from === 'new'}
              onChange={() => edit({ from: 'new' })}
              label="A new repository"
              note="Iglu creates it for you at the provider, named by your firm’s rules."
            />
          )}
          <Choice
            name={formId}
            checked={d.from === 'existing'}
            onChange={() => edit({ from: 'existing' })}
            label="Existing repositories"
            note="Repositories you can already reach."
          />
          <Choice name={formId} checked={d.from === 'blank'} onChange={() => edit({ from: 'blank' })} label="Nothing yet" note="Add repositories and igloos later." />
        </fieldset>
        {d.from === 'new' && (
          <div className="page__form" data-tour="project-new-repo">
            <Select
              label="Where"
              value={d.location}
              onChange={(e) => edit({ location: e.target.value, visibility: '', template: '' })}
              help={location?.description || undefined}
              error={failed('location')}
            >
              {choices.locations.map((l) => (
                <option key={l.id} value={l.id}>
                  {l.name}
                </option>
              ))}
            </Select>
            {choices.naming_rules.length > 1 && (
              <Select label="Naming rule" value={d.rule} onChange={(e) => edit({ rule: e.target.value, name_edit: '' })} error={failed('naming_rule')}>
                {choices.naming_rules.map((r) => (
                  <option key={r.id} value={r.id}>
                    {r.name}
                  </option>
                ))}
              </Select>
            )}
            {rule?.user_editable === 'editable_within_rules' ? (
              <TextField
                label="Repository name"
                value={d.name_edit || preview?.name || ''}
                spellCheck={false}
                help={preview?.prefix ? `It must start with ${preview.prefix}.` : 'You may change the generated name within the rule.'}
                onChange={(e) => edit({ name_edit: e.target.value })}
                error={failed('repo_name') || failed('name_edit')}
              />
            ) : (
              <p className="field__help" aria-live="polite" data-tour="project-name-preview">
                Repository name: <strong>{preview?.name || '…'}</strong>
              </p>
            )}
            {preview && <NameCheck preview={preview} />}
            {problem?.suggestion && (
              <p className="notice" role="status">
                {problem.text}{' '}
                <Button variant="ghost" onClick={() => edit({ name_edit: problem.suggestion! })}>
                  Use {problem.suggestion}
                </Button>
              </p>
            )}
            {choices.git_push && starters.length > 0 ? (
              <Select
                label="Starter"
                value={d.template}
                onChange={(e) => edit({ template: e.target.value })}
                help="Committed as you from your first igloo for the project."
                error={failed('template')}
              >
                <option value="">No starter: an empty repository</option>
                {starters.map((t) => (
                  <option key={t.id} value={t.id}>
                    {t.name}
                  </option>
                ))}
              </Select>
            ) : (
              !choices.git_push && <p className="settings__help">Starters need permission to push from igloos, which your policies don’t give. The repository starts empty.</p>
            )}
            {visibilities.length > 1 && (
              <Select
                label="Visibility"
                value={d.visibility || location?.default_visibility || 'private'}
                onChange={(e) =>
                  edit({
                    visibility: e.target.value as ProjectDraft['visibility'],
                  })
                }
              >
                {visibilities.map((v) => (
                  <option key={v} value={v}>
                    {v === 'private' ? 'Private' : 'Internal to the organisation'}
                  </option>
                ))}
              </Select>
            )}
          </div>
        )}
        {d.from === 'existing' && <RepoPicker picked={d.repos} onChange={(repos) => edit({ repos })} />}
        {problem && !problem.field && !problem.suggestion && (
          <p className="notice notice--error" role="alert">
            {problem.text}
          </p>
        )}
        <p className="page__actions">
          <Button onClick={() => navigate('/projects')}>Cancel</Button>
          <Button variant="primary" type="submit" loading={sending} disabled={!d.name.trim() || (d.from === 'existing' && d.repos.length === 0)} data-tour="project-create">
            {d.from === 'new' ? 'Create project and repository' : 'Create project'}
          </Button>
        </p>
      </form>
    </main>
  )
}

function NameCheck({ preview }: { preview: NamePreview }) {
  if (preview.violations.length > 0) {
    return (
      <ul className="notice notice--error" role="alert">
        {preview.violations.map((v) => (
          <li key={v.code}>{v.message}</li>
        ))}
      </ul>
    )
  }
  if (!preview.available) {
    return (
      <p className="notice notice--error" role="alert">
        {preview.provider_message || 'That name is taken.'}
        {preview.suggestion && ` Try ${preview.suggestion}.`}
      </p>
    )
  }
  return (
    <p className="field__help" role="status">
      {preview.provider_checked ? 'Free at the provider.' : preview.provider_message || 'Not checked at the provider yet.'}
    </p>
  )
}

function RepoPicker({ picked, onChange }: { picked: RepoRef[]; onChange: (r: RepoRef[]) => void }) {
  const loaded = useLoad(() => getJSON<{ repos: Repo[] }>('/api/repos'))
  if (loaded.status === 'loading') return <Skeleton label="Loading your repositories" lines={3} />
  if (loaded.status === 'error') {
    return (
      <ErrorState title="Unable to load your repositories" onRetry={loaded.retry}>
        Check your connection and try again.
      </ErrorState>
    )
  }
  if (loaded.data.repos.length === 0) return <EmptyState title="No repositories you can reach">Sign in with GitHub or Microsoft on your Profile page to see yours.</EmptyState>
  const has = (r: Repo) => picked.some((p) => p.provider === r.provider && p.full_name === r.full_name)
  return (
    <fieldset className="checks" data-tour="project-existing-repos">
      <legend>Repositories</legend>
      {loaded.data.repos.map((r) => (
        <div className="check" key={r.provider + r.full_name}>
          <input
            id={`repo-${r.provider}-${r.full_name}`}
            type="checkbox"
            className="check__box"
            checked={has(r)}
            onChange={(e) =>
              onChange(
                e.target.checked
                  ? [...picked, { provider: r.provider, full_name: r.full_name }]
                  : picked.filter((p) => !(p.provider === r.provider && p.full_name === r.full_name)),
              )
            }
          />
          <label className="check__label" htmlFor={`repo-${r.provider}-${r.full_name}`}>
            {r.full_name}
          </label>
          <p className="check__note">{providerName(r.provider)}</p>
        </div>
      ))}
    </fieldset>
  )
}

function Choice({ name, checked, onChange, label, note }: { name: string; checked: boolean; onChange: () => void; label: string; note: string }) {
  const id = useId()
  return (
    <div className="check">
      <input id={id} type="radio" className="check__box" name={name} checked={checked} onChange={onChange} aria-describedby={`${id}-note`} />
      <label className="check__label" htmlFor={id}>
        {label}
      </label>
      <p id={`${id}-note`} className="check__note">
        {note}
      </p>
    </div>
  )
}
