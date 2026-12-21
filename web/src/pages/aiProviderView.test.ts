import { describe, expect, it } from 'vitest'
import { bodyOf, draftOf, keptDraft, linesOf, usageTotals } from './aiProviderView'

describe('AI provider drafts', () => {
  it('turns lines and commas into lists and back', () => {
    expect(linesOf(' a.example\n\n*.b.example, c.example:8443 ')).toEqual(['a.example', '*.b.example', 'c.example:8443'])
    const d = draftOf({
      id: 'gw',
      name: 'Gateway',
      description: '',
      egress_domains: ['a.example', 'b.example'],
      extension_ids: ['x.y'],
      via_gateway: true,
      data_terms_url: ' https://t.example ',
      enabled: false,
      version: 2,
      updated_at: '',
    })
    expect(d.domains).toBe('a.example\nb.example')
    expect(bodyOf(d)).toEqual({ name: 'Gateway', description: '', egress_domains: ['a.example', 'b.example'], extension_ids: ['x.y'], via_gateway: true, data_terms_url: 'https://t.example', enabled: false })
  })
  it('keeps only a draft of the right shape', () => {
    expect(keptDraft(draftOf(undefined))).toEqual(draftOf(undefined))
    expect(keptDraft({ ...draftOf(undefined), enabled: 'yes' })).toBeUndefined()
    expect(keptDraft(null)).toBeUndefined()
  })
})

describe('AI usage totals', () => {
  it('sums each provider over days and counts its igloos once', () => {
    const row = (provider: string, igloo: string, day: string, requests: number) => ({
      provider,
      igloo_id: igloo,
      igloo_name: '',
      owner_id: 'o',
      owner_name: '',
      day,
      requests,
      bytes_up: requests * 10,
      bytes_down: requests * 100,
    })
    expect(usageTotals([row('gw', 'a', '2026-12-21', 2), row('copilot', 'a', '2026-12-21', 5), row('gw', 'a', '2026-12-20', 3), row('gw', 'b', '2026-12-20', 1)])).toEqual([
      { provider: 'gw', requests: 6, bytesUp: 60, bytesDown: 600, igloos: 2 },
      { provider: 'copilot', requests: 5, bytesUp: 50, bytesDown: 500, igloos: 1 },
    ])
  })
})
