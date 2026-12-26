import { useEffect, useId, useState, type ReactNode, useRef } from 'react'
import { Link } from 'react-router'
import { ApiError, getJSON, sendJSON } from '../api/client'
import type { components } from '../api/schema'
import { Button, EmptyState, ErrorState, Select, Skeleton, TextField } from '../components'
import { useAtHome } from './atHome'
import { formField, newProjectBody, previewBody, shownFields, reposPath, starterFits, type ProjectChoices, type ProjectDetail, type ProjectDraft, type RepoRef } from './projectView'
import './shell.css'
import { useLoad } from './useLoad'
import { useMicrosoft } from './useMicrosoft'

type NamePreview = components['schemas']['NamePreview']
type Repo = components['schemas']['Repo']

export const providerName = (p: string) => (p === 'azure_devops' ? 'Azure DevOps' : 'GitHub')

/** Whether the person can have Iglu make a repository at all. */
export const mayCreateRepos = (c: ProjectChoices) => c.create_repos && c.locations.length > 0 && c.naming_rules.length > 0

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

/** The state of a new project (spec §10.1), for the New project page and the new-igloo dialog; with `of`, of a new repository for that project. */
export function useProjectForm(choices: ProjectChoices, onCreated: (p: ProjectDetail) => void, initial?: ProjectDraft['from'], of?: ProjectDetail) {
  const canCreate = mayCreateRepos(choices)
  const [d, setD] = useState<ProjectDraft>({
    ...emptyDraft,
    from: initial ?? (canCreate ? 'new' : 'existing'),
    location: choices.locations[0]?.id ?? '',
    rule: choices.naming_rules[0]?.id ?? '',
    ...(of && { name: of.name, group: of.group?.id }),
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
    let current = true
    const timer = setTimeout(() => {
      sendJSON<NamePreview>('POST', '/api/naming/preview', previewBody(d)).then(
        (p) => current && setPreview(p),
        () => current && setPreview(undefined),
      )
    }, 300)
    return () => {
      current = false
      clearTimeout(timer)
    }
  }, [d.from, d.name, d.location, d.rule, d.name_edit, d.group])

  const ready = !!d.name.trim() && !(d.from === 'existing' && d.repos.length === 0)
  const submit = () => {
    setSending(true)
    setProblem(undefined)
    const body = newProjectBody(d)
    sendJSON<ProjectDetail>('POST', of ? `/api/projects/${of.id}/create-repo` : '/api/projects', of ? body.new_repo : body).then(
      onCreated,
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
          field: typeof details.field === 'string' ? formField(details.field) : undefined,
          text: detail || 'Unable to make the project. Check your connection and try again.',
        })
      },
    )
  }
  const failed = (field: string) => (problem?.field === field ? problem.text : undefined)
  return { choices, canCreate, d, edit, preview, problem, sending, ready, submit, failed, location, rule, starters, visibilities }
}

/** The new project's fields; children are drawn under the description. */
export function ProjectFields({ form, nameLabel = 'Name', children }: { form: ReturnType<typeof useProjectForm>; nameLabel?: string; children?: ReactNode }) {
  const { choices, d, edit, problem, failed, rule } = form
  return (
    <>
      <TextField label={nameLabel} value={d.name} maxLength={100} onChange={(e) => edit({ name: e.target.value, ...(rule?.user_editable !== 'editable_within_rules' && { name_edit: '' }) })} error={failed('name')} required />
      <TextField label="Description" value={d.description} maxLength={500} help="Optional. Say what the work is." onChange={(e) => edit({ description: e.target.value })} />
      {children}
      {choices.groups.length > 1 && (
        <Select label="Group" value={d.group ?? choices.groups[0].id} onChange={(e) => edit({ group: e.target.value, name_edit: '' })} help="Who the project is for. A naming rule may use its name." error={failed('group')}>
          {choices.groups.map((g) => (
            <option key={g.id} value={g.id}>
              {g.name}
            </option>
          ))}
        </Select>
      )}
      {d.from === 'new' && <NewRepoFields form={form} />}
      {d.from === 'existing' && <RepoPicker picked={d.repos} onChange={(repos) => edit({ repos })} />}
      {problem && !problem.suggestion && !shownFields.concat('name', 'group').includes(problem.field ?? '') && (
        <p className="notice notice--error" role="alert">
          {problem.text}
        </p>
      )}
    </>
  )
}

/** Where a new repository goes and what it starts with. */
export function NewRepoFields({ form }: { form: ReturnType<typeof useProjectForm> }) {
  const { choices, d, edit, preview, problem, failed, location, rule, starters, visibilities } = form
  return (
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
      {location && (
        <p className="field__help" data-tour="project-default-branch">
          Default branch: <strong>{location.default_branch || 'main'}</strong>
        </p>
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
  )
}

/** A project made inside the new-igloo dialog's "Start from" step (spec §10.1, §6), which then carries on with it. */
export function ProjectStart({ choices, from, onMade }: { choices: ProjectChoices; from: 'new' | 'existing'; onMade: (p: ProjectDetail) => void }) {
  const form = useProjectForm(choices, onMade, from)
  return (
    // Enter makes the project, rather than submitting the dialog around it.
    <div
      className="page__form"
      data-tour="new-igloo-project"
      onKeyDown={(e) => {
        if (e.key !== 'Enter' || !(e.target instanceof HTMLInputElement)) return
        e.preventDefault()
        if (form.ready && !form.sending) form.submit()
      }}
    >
      <ProjectFields form={form} nameLabel="Project name" />
      <p className="page__actions">
        <Button onClick={form.submit} loading={form.sending} disabled={!form.ready} data-tour="new-igloo-project-create">
          {from === 'new' ? 'Create project and repository' : 'Create project'}
        </Button>
      </p>
    </div>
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
  const microsoft = useMicrosoft()
  const atHome = useAtHome()
  const fresh = useRef(false)
  const loaded = useLoad(() => getJSON<{ repos: Repo[] }>(reposPath(fresh.current)))
  const refresh = (
    <div>
      <Button
        variant="ghost"
        onClick={() => {
          fresh.current = true
          loaded.retry()
        }}
      >
        Refresh list
      </Button>
    </div>
  )
  if (loaded.status === 'loading') return <Skeleton label="Loading your repositories" lines={3} />
  if (loaded.status === 'error') {
    return (
      <ErrorState title="Unable to load your repositories" onRetry={loaded.retry}>
        Check your connection and try again.
      </ErrorState>
    )
  }
  if (loaded.data.repos.length === 0)
    return (
      <>
        <EmptyState title="No repositories you can reach">{atHome ? <Link to="/home-settings/github">Connect GitHub in Home settings</Link> : microsoft ? 'Sign in with GitHub or Microsoft on your Profile page to see yours.' : 'Sign in with GitHub on your Profile page to see yours.'}</EmptyState>
        {refresh}
      </>
    )
  const has = (r: Repo) => picked.some((p) => p.provider === r.provider && p.full_name === r.full_name)
  return (
    <fieldset className="checks" data-tour="project-existing-repos">
      <legend>Repositories</legend>
      {refresh}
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

export function Choice({ name, checked, onChange, label, note }: { name: string; checked: boolean; onChange: () => void; label: string; note: string }) {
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
