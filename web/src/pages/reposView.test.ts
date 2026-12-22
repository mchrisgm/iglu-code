import { describe, expect, it } from 'vitest'
import { filterRepos } from './reposView'

const repo = (provider: 'github' | 'azure_devops', full_name: string, can_push: boolean) => ({ provider, full_name, can_push })

describe('repos page', () => {
  const all = [repo('github', 'firm/risk-model', true), repo('github', 'firm/docs', false), repo('azure_devops', 'firm/desk/risk', true)]

  it('lists one provider, searched by name and held to the ones you can push to', () => {
    expect(filterRepos(all, 'github', '', false).map((r) => r.full_name)).toEqual(['firm/risk-model', 'firm/docs'])
    expect(filterRepos(all, 'github', ' RISK ', false).map((r) => r.full_name)).toEqual(['firm/risk-model'])
    expect(filterRepos(all, 'github', '', true).map((r) => r.full_name)).toEqual(['firm/risk-model'])
    expect(filterRepos(all, 'azure_devops', 'docs', false)).toEqual([])
  })
})
