import { describe, expect, it } from 'vitest'
import type { Me } from '../api/client'
import { countText, matches, resultOptions, staticOptions, type SearchResult } from './searchView'

const r = (over: Partial<SearchResult>): SearchResult => ({ type: 'igloo', id: 'i1', title: 'risk-model', subtitle: '', pinned: false, ...over })

describe('search options', () => {
  it('offers Start on a stopped igloo, never on a running one', () => {
    expect(resultOptions(r({ status: 'stopped', link: '/igloos/i1' })).map((o) => o.label)).toEqual(['risk-model', 'Start igloo risk-model'])
    expect(resultOptions(r({ status: 'running', link: '/igloos/i1' })).map((o) => o.label)).toEqual(['risk-model'])
  })

  it('opens a site at its address first', () => {
    const opts = resultOptions(r({ type: 'site', id: 's1', title: 'myriskapp', address: 'https://myriskapp.iglu.example/', link: '/sites/s1' }))
    expect(opts.map((o) => o.label)).toEqual(['Open site myriskapp', 'Manage site myriskapp'])
    expect(opts[0].act).toEqual({ kind: 'site', address: 'https://myriskapp.iglu.example/' })
  })

  it('asks for data the person cannot see in admin, and goes to settings sections', () => {
    expect(resultOptions(r({ type: 'data_source', id: 'trades-uat', title: 'trades-uat' }))[0].label).toBe('Request access to trades-uat')
    expect(resultOptions(r({ type: 'data_source', id: 'trades-uat', title: 'trades-uat', link: '/admin/data-sources/trades-uat' }))[0].act).toEqual({ kind: 'go', to: '/admin/data-sources/trades-uat' })
    expect(resultOptions(r({ type: 'setting_category', id: 'hosting_web_names', title: 'Hosting & web names', link: '/admin/settings/hosting_web_names' }))[0].label).toBe(
      'Go to Settings → Hosting & web names',
    )
  })

  it('lists only the admin pages the person can open', () => {
    const me = { permissions: ['groups.read'], owns_groups: false, review_items: 0, data_requests: 0, approvals: 1 } as unknown as Me
    const labels = staticOptions(me).map((o) => o.label)
    expect(labels).toContain('Go to My approvals')
    expect(labels).toContain('Go to Admin → Groups')
    expect(labels).not.toContain('Go to Admin → Settings')
    expect(labels).toContain('Finish all my running igloos')
    expect(labels).toContain('Report a problem')
  })

  it('offers Team templates only to someone who sees any', () => {
    const me = { permissions: [], owns_groups: false, review_items: 0, data_requests: 0, approvals: 0, team_templates: true } as unknown as Me
    expect(staticOptions(me).map((o) => o.label)).toContain('Go to Team templates')
    expect(staticOptions({ ...me, team_templates: false }).map((o) => o.label)).not.toContain('Go to Team templates')
  })

  it('offers My jobs only to someone who has any use for it', () => {
    const me = { permissions: [], owns_groups: false, review_items: 0, data_requests: 0, approvals: 0, jobs: true } as unknown as Me
    expect(staticOptions(me).map((o) => o.label)).toContain('Go to My jobs')
    expect(staticOptions({ ...me, jobs: false }).map((o) => o.label)).not.toContain('Go to My jobs')
    expect(resultOptions(r({ type: 'job', id: 'j1', title: 'Nightly risk report', link: '/igloos/i1?tab=jobs&job=j1' }))[0].act).toEqual({ kind: 'go', to: '/igloos/i1?tab=jobs&job=j1' })
  })

  it('matches every typed word', () => {
    expect(matches('Finish all my running igloos', 'fin run')).toBe(true)
    expect(matches('Finish all my running igloos', 'fin stop')).toBe(false)
    expect(countText(0)).toBe('No results')
    expect(countText(1)).toBe('1 result')
  })
})

it('opens a provider repository of no project in a new igloo', () => {
  const [o] = resultOptions({ type: 'repo', id: 'azure_devops firm/Quant/pricing', title: 'firm/Quant/pricing', subtitle: 'Azure DevOps repository', pinned: false })
  expect(o?.act).toEqual({ kind: 'new-igloo', repo: { provider: 'azure_devops', full_name: 'firm/Quant/pricing' } })
})
