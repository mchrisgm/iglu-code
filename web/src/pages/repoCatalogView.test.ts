import { describe, expect, it } from 'vitest'
import { identityWarning, keptCatalogDraft, locationBody, locationDraft, protectionBody, protectionDraft, protectionRules, ruleBody, ruleDraft, splitList, templateBody, templateDraft } from './repoCatalogView'

describe('splitList', () => {
  it('splits on commas and lines, drops blanks and repeats', () => {
    expect(splitList('admin, test\n\nadmin ,  ')).toEqual(['admin', 'test'])
  })
})

describe('ruleBody', () => {
  it('leaves empty lengths to the server and lists reserved words', () => {
    const body = ruleBody({
      ...ruleDraft(),
      name: ' Team repos ',
      reserved: 'admin, iglu',
    })
    expect(body.name).toBe('Team repos')
    expect(body.min_len).toBeUndefined()
    expect(body.reserved_words).toEqual(['admin', 'iglu'])
  })
  it('sends typed lengths as numbers', () => {
    expect(ruleBody({ ...ruleDraft(), min_len: '3', max_len: '40' })).toMatchObject({ min_len: 3, max_len: 40 })
  })
})

describe('locationBody', () => {
  it('drops the other provider’s fields', () => {
    const d = {
      ...locationDraft(),
      provider: 'github' as const,
      ado_project: 'Quant',
      github_team_slug: 'devs',
    }
    expect(locationBody(d)).toMatchObject({
      ado_project: '',
      github_team_slug: 'devs',
    })
    expect(locationBody({ ...d, provider: 'azure_devops' })).toMatchObject({
      ado_project: 'Quant',
      github_team_slug: '',
    })
  })
})

describe('protectionBody', () => {
  it('sends a check on each line and no approvals without pull requests', () => {
    const d = { ...protectionDraft(), name: ' Main ', min_reviewers: '2', checks: 'build (linux, amd64)\n\nchecks\nchecks' }
    expect(protectionBody(d)).toEqual({ name: 'Main', description: '', require_pull_requests: true, min_reviewers: 2, block_force_push: true, required_checks: ['build (linux, amd64)', 'checks'] })
    expect(protectionBody({ ...d, require_pull_requests: false }).min_reviewers).toBe(0)
  })
})

describe('protectionRules', () => {
  it('says each rule that is on', () => {
    expect(protectionRules({ name: 'x', require_pull_requests: true, min_reviewers: 1, block_force_push: true, required_checks: ['a', 'b'] })).toEqual(['Pull requests with 1 approval', 'No force pushes', '2 checks must pass'])
    expect(protectionRules({ name: 'x', require_pull_requests: true, min_reviewers: 0, block_force_push: false })).toEqual(['Pull requests'])
  })
})

describe('identityWarning', () => {
  it('names the providers where branches stay open', () => {
    expect(identityWarning({ github: true, azure_devops: true })).toBe('')
    expect(identityWarning({ github: true, azure_devops: false })).toContain('on Azure DevOps.')
    expect(identityWarning({ github: false, azure_devops: false })).toContain('on GitHub or Azure DevOps.')
    // Without Microsoft sign-in there is nothing at Azure DevOps to protect.
    expect(identityWarning({ github: true, azure_devops: false }, false)).toBe('')
    expect(identityWarning({ github: false, azure_devops: false }, false)).toContain('on GitHub.')
  })
})

describe('templateBody', () => {
  it('lists placeholders', () => {
    expect(templateBody({ ...templateDraft(), placeholders: 'project, owner_name' }).placeholders).toEqual(['project', 'owner_name'])
  })
})

describe('keptCatalogDraft', () => {
  it('takes back a draft of the same shape only', () => {
    const empty = locationDraft()
    expect(keptCatalogDraft({ ...empty, id: 'x' }, empty)?.id).toBe('x')
    expect(keptCatalogDraft({ ...empty, enabled: 'yes' }, empty)).toBeUndefined()
    expect(keptCatalogDraft('nope', empty)).toBeUndefined()
  })
})
