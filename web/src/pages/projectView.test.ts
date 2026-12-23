import { describe, expect, it } from 'vitest'
import { activityText, byProject, newProjectBody, previewBody, protectionText, setupSummary, starterFits, stepText, type ProjectSetup, reposPath, editProjectBody, formField } from './projectView'

const setup = (patch: Partial<ProjectSetup>): ProjectSetup => ({
  location: 'firm-github',
  provider: 'github',
  full_name: 'firm/risk-lab',
  visibility: 'private',
  default_branch: 'main',
  repo_step: 'done',
  team_step: 'skipped',
  commit_step: 'done',
  problem: '',
  protect_step: 'skipped',
  protect_problem: '',
  updated_at: '2026-12-21T10:00:00Z',
  ...patch,
})

describe('project setup', () => {
  it('says each step in words', () => {
    expect(stepText('pending')).toBe('Waiting for an igloo')
    expect(stepText('failed')).toBe('Failed')
  })
  it('names the half-done state the spec names, with Retry', () => {
    expect(
      setupSummary(
        setup({
          commit_step: 'failed',
          problem: 'Repository created; initial commit failed: x',
        }),
      ),
    ).toEqual({
      tone: 'error',
      text: 'Repository created; initial commit failed: x',
      retry: true,
    })
    expect(setupSummary(setup({ team_step: 'failed', problem: '' }))).toEqual({
      tone: 'error',
      text: 'Repository created; the team was not added.',
      retry: true,
    })
  })
  it('asks for an igloo while the initial commit waits', () => {
    expect(setupSummary(setup({ commit_step: 'pending' }))).toEqual({
      tone: 'waiting',
      text: 'Repository created. The starter is committed when an igloo for this project first runs.',
      retry: false,
    })
    expect(setupSummary(setup({}))).toEqual({
      tone: 'done',
      text: 'Repository created and set up.',
      retry: false,
    })
  })
})

describe('branch protection of a new repository', () => {
  it('tells none apart from skipped, and says what it waits for', () => {
    expect(protectionText(setup({}))).toBe('None')
    expect(protectionText(setup({ protect_problem: 'No identity.' }))).toBe('Skipped')
    expect(protectionText(setup({ commit_step: 'pending', protect_step: 'pending' }))).toBe('After the first commit')
    expect(protectionText(setup({ protect_step: 'pending' }))).toBe('Soon')
    expect(protectionText(setup({ protect_step: 'done' }))).toBe('Done')
  })
  it('warns with Retry when the branch is left open', () => {
    expect(setupSummary(setup({ protect_problem: 'Branch protection was skipped: no identity.' }))).toEqual({ tone: 'error', text: 'Branch protection was skipped: no identity.', retry: true })
  })
})

describe('starters by location', () => {
  it('copies another repository only as a GitHub template into GitHub', () => {
    const github = { source: 'template_repo' as const, ref: 'firm/starter' }
    expect(starterFits(github, 'github')).toBe(true)
    expect(starterFits(github, 'azure_devops')).toBe(false)
    expect(starterFits({ source: 'template_repo', ref: 'firm/proj/starter' }, 'github')).toBe(false)
    expect(starterFits({ source: 'builtin', ref: 'blank' }, 'azure_devops')).toBe(true)
  })
})

describe('the new project body', () => {
  it('sends only what the person chose', () => {
    expect(
      newProjectBody({
        name: ' Risk Lab ',
        description: '',
        from: 'blank',
        location: 'x',
        rule: '',
        name_edit: '',
        template: '',
        visibility: '',
        repos: [],
      }),
    ).toEqual({ name: 'Risk Lab' })
    expect(
      newProjectBody({
        name: 'Risk Lab',
        description: 'Desk tools',
        from: 'new',
        location: 'firm-github',
        rule: 'team',
        name_edit: 'risk-lab-2',
        template: 'blank',
        visibility: 'internal',
        repos: [],
      }),
    ).toEqual({
      name: 'Risk Lab',
      description: 'Desk tools',
      new_repo: {
        location: 'firm-github',
        naming_rule: 'team',
        name: 'risk-lab-2',
        template: 'blank',
        visibility: 'internal',
      },
    })
    expect(
      newProjectBody({
        name: 'A',
        description: '',
        from: 'existing',
        location: '',
        rule: '',
        name_edit: '',
        template: '',
        visibility: '',
        repos: [{ provider: 'github', full_name: 'firm/app' }],
      }),
    ).toEqual({
      name: 'A',
      repos: [{ provider: 'github', full_name: 'firm/app' }],
    })
  })
})

describe('the name preview', () => {
  it('sends an edited name as edited, and the project as {name}', () => {
    const d = { name: ' Risk Lab ', description: '', from: 'new' as const, location: 'x', rule: '', name_edit: 'risk-2', template: '', visibility: '' as const, repos: [] }
    expect(previewBody(d)).toEqual({ rule: undefined, project: 'Risk Lab', name: 'Risk Lab', location: 'x', edited: 'risk-2' })
  })
})

describe('the chosen group', () => {
  it('feeds the preview and the new project', () => {
    const d = { name: 'Lab', description: '', from: 'new' as const, location: 'x', rule: '', name_edit: '', template: '', visibility: '' as const, repos: [], group: 'g2' }
    expect(previewBody(d).group).toBe('g2')
    expect(newProjectBody(d).group).toBe('g2')
    expect(newProjectBody({ ...d, group: undefined })).not.toHaveProperty('group')
  })
})

describe('the dashboard by project', () => {
  it('groups igloos under their project, with the rest last', () => {
    const igloos: { id: string; project_id?: string }[] = [{ id: '1', project_id: 'p2' }, { id: '2' }, { id: '3', project_id: 'p1' }, { id: '4', project_id: 'gone' }]
    const projects = [
      { id: 'p1', name: 'Alpha' },
      { id: 'p2', name: 'Beta' },
    ]
    expect(byProject(igloos, projects)).toEqual([
      { project: { id: 'p1', name: 'Alpha' }, igloos: [igloos[2]] },
      { project: { id: 'p2', name: 'Beta' }, igloos: [igloos[0]] },
      { igloos: [igloos[1], igloos[3]] },
    ])
  })
  it('keeps one plain list when no igloo has a project', () => {
    expect(byProject<{ id: string; project_id?: string }>([{ id: '1' }], [])).toEqual([{ igloos: [{ id: '1' }] }])
  })
})

describe('activityText', () => {
  it('reads known actions and keeps unknown ones', () => {
    expect(activityText('project.repo_add')).toBe('Added a repository')
    expect(activityText('project.future')).toBe('project.future')
  })
  it('never reads a failure as done', () => {
    expect(activityText('project.initial_commit', true)).toBe('Could not commit the starter')
    expect(activityText('project.protection_skip', true)).toBe('Left the default branch unprotected')
    expect(activityText('project.repo_create', true)).toBe('Failed: Created the repository')
  })
})

describe('reposPath', () => {
  it('asks the providers again only for a refresh', () => {
    expect(reposPath(false)).toBe('/api/repos')
    expect(reposPath(true)).toBe('/api/repos?refresh=true')
  })
})

describe('editProjectBody', () => {
  const p = { name: 'Risk', description: 'Daily', group: { id: 'g1', name: 'Quant' } }
  it('sends only what changed, and an empty group to clear it', () => {
    expect(editProjectBody(p, { name: ' Risk ', description: 'Daily', group: 'g1' })).toBeNull()
    expect(editProjectBody(p, { name: 'Exposure', description: 'Daily', group: '' })).toEqual({ name: 'Exposure', group: '' })
    expect(editProjectBody({ ...p, group: undefined }, { name: 'Risk', description: '', group: '' })).toEqual({ description: '' })
  })
})

describe('formField', () => {
  it('names the field of the form that a refusal of the new repository is about', () => {
    expect(['new_repo.location', 'new_repo.name', 'new_repo.template', 'name'].map(formField)).toEqual(['location', 'repo_name', 'template', 'name'])
  })
})
