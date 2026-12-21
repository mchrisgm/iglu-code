import { describe, expect, it } from 'vitest'
import { bodyOf, draftOf, keptDraft, linesOf } from './aiProviderView'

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
