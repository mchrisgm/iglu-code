import { useId, useRef, useState, type FormEvent } from 'react'
import { Link, useNavigate, useOutletContext, useParams } from 'react-router'
import { ApiError, getJSON, sendJSON, type Me } from '../api/client'
import { Button, ButtonLink, Checkbox, Dialog, EmptyState, ErrorState, Select, Skeleton, TextField, StatusBadge } from '../components'
import { SwitchedOff, useAtHome } from './atHome'
import { NewIgloo } from './NewIgloo'
import { PersonPicker } from './PersonPicker'
import { Choice, mayCreateRepos, NewRepoFields, ProjectFields, providerName, useProjectForm } from './ProjectFields'
import { activityText, editProjectBody, protectionText, setupSummary, shownFields, stepText, type Project, type ProjectChoices, type ProjectDetail, type RepoRef } from './projectView'
import './shell.css'
import { useLoad } from './useLoad'
import { useMicrosoft } from './useMicrosoft'
import { dateFormat, timeZone } from '../time'


const when = dateFormat({ dateStyle: 'medium' }).format
/** People to share a project with (spec §10.1): two letters of a name first. */
const findPeople = (q: string) =>
  q.trim().length < 2 ? Promise.resolve([]) : getJSON<{ people: { id: string; name: string }[] }>(`/api/projects/people?q=${encodeURIComponent(q.trim())}`).then((r) => r.people)
const back = (
  <Link to="/projects" className="page__back">
    All projects
  </Link>
)

/** Projects (spec §10.1): the person's projects and those shared with them. */
export function Projects() {
  // Those who manage projects can reach anyone's, to change its owner.
  const me = useOutletContext<Me | undefined>()
  const every = useRef(false)
  const [showAll, setShowAll] = useState(false)
  const loaded = useLoad(() => Promise.all([getJSON<{ projects: Project[] }>(every.current ? '/api/projects?all=true' : '/api/projects'), getJSON<ProjectChoices>('/api/projects/choices')]))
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
      <p className="page__hint">A project keeps a piece of work’s repositories, igloos and sites together{me?.home ? '' : ', and who works on it'}.</p>
      {!me?.home && me?.permissions.includes('catalog.projects.manage') && (
        <Checkbox
          label="Show everyone’s projects"
          checked={showAll}
          onChange={(e) => {
            every.current = e.target.checked
            setShowAll(e.target.checked)
            loaded.retry()
          }}
        />
      )}
      {loaded.status === 'loading' && <Skeleton label="Loading your projects" lines={5} />}
      {loaded.status === 'error' && (
        <ErrorState title="Unable to load your projects" onRetry={loaded.retry}>
          Check your connection and try again.
        </ErrorState>
      )}
      {loaded.status === 'ready' &&
        (loaded.data[0].projects.length === 0 ? (
          <EmptyState title="No projects yet" action={newButton || undefined}>
            {choices?.enabled ? (
              'Make one to keep a repository and its igloos together.'
            ) : me?.home ? (
              <SwitchedOff feature="GitHub" />
            ) : (
              'Your policies don’t let you make projects. A collaborator can add you to theirs.'
            )}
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
  const [editing, setEditing] = useState(false)
  const [handing, setHanding] = useState(false)
  const [owner, setOwner] = useState('')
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
            <StatusBadge tone="info">{`Wall crossing until ${new Date(p.crossing.expires_at ?? '').toLocaleDateString(undefined, { timeZone: timeZone() })}`}</StatusBadge>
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
            <dt>Branch protection</dt>
            <dd>{protectionText(p.setup)}</dd>
          </dl>
          {summary.retry && p.can_manage && (
            <Button loading={busy === 'retry'} onClick={() => run('retry', sendJSON<ProjectDetail>('POST', `${base}/retry`))} data-tour="project-retry">
              Retry
            </Button>
          )}
        </section>
      )}
      <Repos project={p} busy={busy} run={run} onChanged={onChanged} />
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
                  <span>{activityText(a.action, a.failed)}</span>
                </div>
              </li>
            ))}
          </ul>
        )}
      </section>
      <p className="page__actions">
        {p.can_manage && !p.archived_at && (
          <Button onClick={() => setEditing(true)} data-tour="project-edit">
            Edit
          </Button>
        )}
        {p.can_change_owner && (
          <Button onClick={() => setHanding(true)} data-tour="project-change-owner">
            Change owner
          </Button>
        )}
        <ButtonLink href={`${base}/export`} download variant="ghost" data-tour="project-export">
          Export settings
        </ButtonLink>
        {p.can_manage && !p.archived_at && (
          <Button variant="danger" onClick={() => setArchiving(true)} data-tour="project-archive">
            Archive project
          </Button>
        )}
      </p>
      {editing && (
        <EditProject
          project={p}
          onClose={() => setEditing(false)}
          onSaved={(r) => {
            setEditing(false)
            onChanged(r)
          }}
        />
      )}
      <Dialog
        open={handing}
        onClose={() => setHanding(false)}
        title={`Change the owner of ${p.name}`}
        footer={
          <>
            <Button onClick={() => setHanding(false)}>Cancel</Button>
            <Button
              variant="primary"
              disabled={!owner || owner === p.owner.id}
              loading={busy === 'owner'}
              onClick={() => {
                setHanding(false)
                setOwner('')
                run('owner', sendJSON<ProjectDetail>('PUT', `${base}/owner`, { owner }))
              }}
            >
              Change owner
            </Button>
          </>
        }
      >
        <p>{p.owner.name} stays as a collaborator, unless their account is suspended or being erased.</p>
        {handing && <PersonPicker label="New owner" value={owner} onChange={setOwner} find={findPeople} />}
      </Dialog>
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
            template: p.setup?.igloo_template,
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

function EditProject({ project: p, onClose, onSaved }: { project: ProjectDetail; onClose: () => void; onSaved: (p: ProjectDetail) => void }) {
  const formId = useId()
  const [edit, setEdit] = useState({ name: p.name, description: p.description, group: p.group?.id ?? '' })
  const [problem, setProblem] = useState<{ field?: string; text: string }>()
  const [sending, setSending] = useState(false)
  // The groups on offer are the reader's, so only the owner is offered them.
  const choices = useLoad(() => getJSON<ProjectChoices>('/api/projects/choices'))
  const own = p.mine && choices.status === 'ready' ? choices.data.groups : []
  const groups = p.group && !own.some((g) => g.id === p.group?.id) ? [p.group, ...own] : own
  const change = (patch: Partial<typeof edit>) => {
    setEdit({ ...edit, ...patch })
    setProblem(undefined)
  }
  const failed = (field: string) => (problem?.field === field ? problem.text : undefined)
  const save = (e: FormEvent) => {
    e.preventDefault()
    const body = editProjectBody(p, edit)
    if (!body) return onClose()
    setSending(true)
    sendJSON<ProjectDetail>('PATCH', `/api/projects/${p.id}`, body).then(onSaved, (err: unknown) => {
      setSending(false)
      const { detail, details } = err instanceof ApiError ? err : new ApiError(0)
      setProblem({ field: typeof details.field === 'string' ? details.field : undefined, text: detail || 'Unable to save. Check your connection and try again.' })
    })
  }
  return (
    <Dialog
      open
      onClose={onClose}
      title="Edit project"
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" type="submit" form={formId} loading={sending} disabled={!edit.name.trim()} data-tour="project-edit-save">
            Save
          </Button>
        </>
      }
    >
      <form id={formId} className="page__form" onSubmit={save} noValidate>
        <TextField label="Name" value={edit.name} maxLength={100} onChange={(e) => change({ name: e.target.value })} error={failed('name')} required />
        <TextField label="Description" value={edit.description} maxLength={500} onChange={(e) => change({ description: e.target.value })} error={failed('description')} />
        {groups.length > 0 && (
          <Select label="Group" value={edit.group} onChange={(e) => change({ group: e.target.value })} help="Who the project is for." error={failed('group')}>
            <option value="">No group</option>
            {groups.map((g) => (
              <option key={g.id} value={g.id}>
                {g.name}
              </option>
            ))}
          </Select>
        )}
        {problem && !['name', 'description', 'group'].includes(problem.field ?? '') && (
          <p className="notice notice--error" role="alert">
            {problem.text}
          </p>
        )}
      </form>
    </Dialog>
  )
}

type Part = {
  project: ProjectDetail
  busy: string
  run: (what: string, r: Promise<ProjectDetail>) => void
}

function Repos({ project: p, busy, run, onChanged }: Part & { onChanged: (p: ProjectDetail) => void }) {
  const microsoft = useMicrosoft()
  const [adding, setAdding] = useState(false)
  const [making, setMaking] = useState(false)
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
        {p.can_manage && (
          <div className="page__actions">
            {!adding && (
              <Button onClick={() => setAdding(true)} data-tour="project-add-repo">
                Add repository
              </Button>
            )}
            <Button onClick={() => setMaking(true)} data-tour="project-create-repo">
              New repository
            </Button>
          </div>
        )}
      </div>
      {making && (
        <CreateRepo
          project={p}
          onClose={() => setMaking(false)}
          onCreated={(r) => {
            setMaking(false)
            onChanged(r)
          }}
        />
      )}
      {adding && (
        <form className="page__form" onSubmit={add} aria-label="Add a repository">
          {microsoft && (
            <Select label="Provider" value={provider} onChange={(e) => setProvider(e.target.value as RepoRef['provider'])}>
              <option value="github">GitHub</option>
              <option value="azure_devops">Azure DevOps</option>
            </Select>
          )}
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

function CreateRepo({ project, onClose, onCreated }: { project: ProjectDetail; onClose: () => void; onCreated: (p: ProjectDetail) => void }) {
  const atHome = useAtHome()
  const loaded = useLoad(() => getJSON<ProjectChoices>('/api/projects/choices'))
  return (
    <Dialog open onClose={onClose} title={`New repository for ${project.name}`}>
      {loaded.status === 'loading' ? (
        <Skeleton label="Loading what you may choose" lines={4} />
      ) : loaded.status === 'error' ? (
        <ErrorState title="Unable to load what you may choose" onRetry={loaded.retry}>
          Check your connection and try again.
        </ErrorState>
      ) : !mayCreateRepos(loaded.data) ? (
        <p>{atHome ? <SwitchedOff feature="GitHub" /> : 'Your policies don’t let you create repositories here. Ask whoever looks after your group’s policies.'}</p>
      ) : (
        <CreateRepoForm project={project} choices={loaded.data} onCreated={onCreated} />
      )}
    </Dialog>
  )
}

function CreateRepoForm({ project, choices, onCreated }: { project: ProjectDetail; choices: ProjectChoices; onCreated: (p: ProjectDetail) => void }) {
  const form = useProjectForm(choices, onCreated, 'new', project)
  const { problem, sending, submit } = form
  return (
    <form
      className="page__form"
      onSubmit={(e) => {
        e.preventDefault()
        submit()
      }}
      noValidate
    >
      <NewRepoFields form={form} />
      {problem && !problem.suggestion && !shownFields.includes(problem.field ?? '') && (
        <p className="notice notice--error" role="alert">
          {problem.text}
        </p>
      )}
      <p className="page__actions">
        <Button variant="primary" type="submit" loading={sending} data-tour="project-create-repo-save">
          Create repository
        </Button>
      </p>
    </form>
  )
}

function Members({ project: p, busy, run }: Part) {
  const [adding, setAdding] = useState('')
  const save = (ids: string[]) => run('members', sendJSON<ProjectDetail>('PUT', `/api/projects/${p.id}/members`, { members: ids }))
  return (
    <section aria-label="Collaborators">
      <h2>Collaborators</h2>
      <p className="settings__help">Collaborators see the project and can make igloos for it. Access to each repository is still decided by its provider.</p>
      {(p.access_warnings ?? []).map((w) => (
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

/** New project (spec §10.1): start from a new repository, existing ones, or nothing. */
export function NewProject() {
  const atHome = useAtHome()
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
        <EmptyState title="Projects are not available to you">{atHome ? <SwitchedOff feature="GitHub" /> : 'Your policies don’t let you make projects. Ask whoever looks after your group’s policies.'}</EmptyState>
      </main>
    )
  }
  return <ProjectForm choices={loaded.data} />
}

function ProjectForm({ choices }: { choices: ProjectChoices }) {
  const navigate = useNavigate()
  const formId = useId()
  const form = useProjectForm(choices, (p) => navigate(`/projects/${p.id}`))
  const { canCreate, d, edit, sending, ready, submit } = form
  return (
    <main className="page">
      {back}
      <h1>New project</h1>
      <form
        id={formId}
        className="page__form"
        onSubmit={(e) => {
          e.preventDefault()
          submit()
        }}
        noValidate
        data-tour="project-form"
      >
        <ProjectFields form={form}>
          <fieldset className="checks" data-tour="project-start-from">
            <legend>Start from</legend>
            {canCreate && (
              <Choice
                name={formId}
                checked={d.from === 'new'}
                onChange={() => edit({ from: 'new' })}
                label="A new repository"
                note="Iglu creates it for you at the provider, named by the rules for new repositories."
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
        </ProjectFields>
        <p className="page__actions">
          <Button onClick={() => navigate('/projects')}>Cancel</Button>
          <Button variant="primary" type="submit" loading={sending} disabled={!ready} data-tour="project-create">
            {d.from === 'new' ? 'Create project and repository' : 'Create project'}
          </Button>
        </p>
      </form>
    </main>
  )
}
