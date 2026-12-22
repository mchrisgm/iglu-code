import type { components, paths } from '../api/schema'

export type Project = components['schemas']['Project']
export type ProjectDetail = components['schemas']['ProjectDetail']
export type ProjectSetup = components['schemas']['ProjectSetup']
export type SetupStep = components['schemas']['SetupStep']
export type NamingRule = components['schemas']['NamingRule']
export type RepoLocation = components['schemas']['RepoLocation']
export type RepoTemplate = components['schemas']['RepoTemplate']
export type RepoRef = components['schemas']['RepoRef']
export type ProjectChoices = paths['/api/projects/choices']['get']['responses']['200']['content']['application/json']

const steps: Record<SetupStep, string> = {
  done: 'Done',
  failed: 'Failed',
  pending: 'Waiting for an igloo',
  skipped: 'Not needed',
}

/** A setup step in words. */
export const stepText = (s: SetupStep) => steps[s]

/** The branch protection step in words (spec §10.1). A repository whose location asks for none says so. */
export function protectionText(st: ProjectSetup): string {
  if (st.protect_step === 'skipped') return st.protect_problem ? 'Skipped' : 'None'
  if (st.protect_step === 'pending') return st.commit_step === 'pending' ? 'After the first commit' : 'Soon'
  return stepText(st.protect_step)
}

/** What the project page says about its new repository's setup (spec §10.1: nothing is silently half-done). */
export function setupSummary(st: ProjectSetup): {
  tone: 'done' | 'waiting' | 'error'
  text: string
  retry: boolean
} {
  if (st.team_step === 'failed')
    return {
      tone: 'error',
      text: st.problem || 'Repository created; the team was not added.',
      retry: true,
    }
  if (st.commit_step === 'failed')
    return {
      tone: 'error',
      text: st.problem || 'Repository created; initial commit failed.',
      retry: true,
    }
  if (st.commit_step === 'pending')
    return {
      tone: 'waiting',
      text: 'Repository created. The starter is committed when an igloo for this project first runs.',
      retry: false,
    }
  // Failed, or skipped because Iglu has no identity there: either way the branch is open.
  if (st.protect_problem)
    return {
      tone: 'error',
      text: st.protect_problem,
      retry: true,
    }
  return { tone: 'done', text: 'Repository created and set up.', retry: false }
}

export type ProjectDraft = {
  name: string
  description: string
  from: 'new' | 'existing' | 'blank'
  location: string
  rule: string
  name_edit: string
  template: string
  visibility: '' | 'private' | 'internal'
  repos: RepoRef[]
  /** The group the project is for, which {group} names; unset means the person's first. */
  group?: string
}

/** Whether a starter can be used there: another repository is only copied by GitHub, from a GitHub template. */
export const starterFits = (t: Pick<RepoTemplate, 'source' | 'ref'>, provider?: RepoLocation['provider']) =>
  t.source !== 'template_repo' || (provider === 'github' && (t.ref ?? '').split('/').length === 2)

/** The name preview for a draft: the person's change as `edited`; {name} is the project's, as at create. */
export function previewBody(d: ProjectDraft) {
  return { rule: d.rule || undefined, project: d.name.trim(), name: d.name.trim(), location: d.location, edited: d.name_edit.trim() || undefined, group: d.group || undefined }
}

/** The form field a refusal's field names: the server says new_repo.location, the form location. */
export const formField = (field: string) => (field === 'new_repo.name' ? 'repo_name' : field.replace(/^new_repo\./, ''))

/** The fields the new-repository part of the form shows an error beside; the rest are shown under it. */
export const shownFields = ['location', 'naming_rule', 'repo_name', 'template']

/** The POST /api/projects body for a draft: only what the person chose. */
export function newProjectBody(d: ProjectDraft): Record<string, unknown> {
  const body: Record<string, unknown> = { name: d.name.trim() }
  if (d.description.trim()) body.description = d.description.trim()
  if (d.group) body.group = d.group
  if (d.from === 'existing' && d.repos.length > 0) body.repos = d.repos
  if (d.from === 'new') {
    const repo: Record<string, string> = { location: d.location }
    if (d.rule) repo.naming_rule = d.rule
    if (d.name_edit.trim()) repo.name = d.name_edit.trim()
    if (d.template) repo.template = d.template
    if (d.visibility) repo.visibility = d.visibility
    body.new_repo = repo
  }
  return body
}

type Named = { id: string; name: string }

/** The Dashboard's igloos grouped by project, by project name, with those of no (or no longer visible) project last. */
export function byProject<T extends { project_id?: string }>(igloos: T[], projects: Named[]): { project?: Named; igloos: T[] }[] {
  const known = new Map(projects.map((p) => [p.id, p]))
  const groups = new Map<string, T[]>()
  const rest: T[] = []
  for (const i of igloos) {
    if (i.project_id && known.has(i.project_id)) groups.set(i.project_id, [...(groups.get(i.project_id) ?? []), i])
    else rest.push(i)
  }
  const out: { project?: Named; igloos: T[] }[] = [...groups].map(([id, list]) => ({ project: known.get(id)!, igloos: list }))
  out.sort((a, b) => a.project!.name.localeCompare(b.project!.name))
  if (rest.length > 0) out.push({ igloos: rest })
  return out
}

const activities: Record<string, string> = {
  'project.create': 'Made the project',
  'project.repo_create': 'Created the repository',
  'project.team_add': 'Added the team to the repository',
  'project.initial_commit': 'Committed the starter',
  'project.initial_commit_failed': 'Could not commit the starter',
  'project.protection_apply': 'Protected the default branch',
  'project.protection_apply_failed': 'Could not protect the default branch',
  'project.protection_skip_failed': 'Left the default branch unprotected',
  'project.starter_download': 'Downloaded the starter',
  'project.starter_refused': 'Was refused the starter',
  'project.repo_add': 'Added a repository',
  'project.repo_remove': 'Removed a repository',
  'project.members_change': 'Changed the collaborators',
  'project.change': 'Changed the project',
  'project.owner_change': 'Changed the owner',
  'project.archive': 'Archived the project',
}

/** What an audited action on a project reads as in its Activity list; an unknown one as itself. */
export const activityText = (action: string, failed = false) =>
  failed ? (activities[`${action}_failed`] ?? `Failed: ${activities[action] ?? action}`) : (activities[action] ?? action)

export type ProjectEdit = { name: string; description: string; group: string }

/** The PATCH /api/projects/{id} body: only what changed; null when nothing did. */
export function editProjectBody(p: Pick<ProjectDetail, 'name' | 'description' | 'group'>, e: ProjectEdit) {
  const body: Partial<ProjectEdit> = {}
  if (e.name.trim() !== p.name) body.name = e.name.trim()
  if (e.description !== p.description) body.description = e.description
  if (e.group !== (p.group?.id ?? '')) body.group = e.group
  return Object.keys(body).length > 0 ? body : null
}

/** The person's repository list; refresh skips the server's five-minute copy (spec §10). */
export const reposPath = (refresh: boolean) => (refresh ? '/api/repos?refresh=true' : '/api/repos')
