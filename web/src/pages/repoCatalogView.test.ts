import { describe, expect, it } from 'vitest'
import { keptCatalogDraft, locationBody, locationDraft, ruleBody, ruleDraft, splitList, templateBody, templateDraft } from './repoCatalogView'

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
