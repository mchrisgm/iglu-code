import { describe, expect, it } from 'vitest'
import { attachable, modeText, statusTone, viaText, type Attachment, type MySource } from './iglooDataView'

const source = (slug: string, more: Partial<MySource> = {}): MySource => ({
  slug, name: slug, description: '', type: 'postgres', environment: 'uat', classification: 'internal', owners: [], tags: [], docs_url: '', options: [], ...more,
})
const option = (mode: 'read' | 'read_write', requires_approval: 'none' | 'owner' = 'none') => ({
  mode, auth_mode: 'service' as const, requires_approval, max_grant_days: 0, auto_attach: false, subpaths: [], rule: { policy: 'Dev', version: 1 }, applied: [], conditions: [],
})

describe('attachable', () => {
  it('offers sources a rule lets you attach now, or a grant covers, and not those already attached', () => {
    const grant = { id: 'g', source: 'c', mode: 'read' as const, auth_mode: 'user_password' as const, subpaths: [], approved_at: '', expires_at: '' }
    const got = attachable(
      [
        source('a', { options: [option('read'), option('read_write')] }),
        source('b', { options: [option('read', 'owner')] }),
        source('c', { options: [option('read', 'owner')], grant }),
        source('d', { options: [option('read')] }),
        source('e'),
      ],
      ['d'],
    )
    expect(got).toEqual([
      { slug: 'a', name: 'a', modes: ['read_write', 'read'] },
      { slug: 'c', name: 'c', modes: ['read'] },
    ])
  })
})

describe('words', () => {
  const a = { via: 'rule', rule: { policy: 'Analyst-Notebook', version: 3 }, status: 'attached' } as Attachment
  it('says where an attachment comes from', () => {
    expect(viaText(a)).toBe('From Analyst-Notebook')
    expect(viaText({ ...a, via: 'request', expires_at: '2027-01-31T00:00:00Z' }, () => '31 Jan 2027')).toBe('Approved request, until 31 Jan 2027')
    expect(viaText({ ...a, via: 'owner_grant', expires_at: '2027-01-31T00:00:00Z' }, () => '31 Jan 2027')).toBe('Granted by an owner, until 31 Jan 2027')
  })
  it('names modes and marks anything not attached', () => {
    expect(modeText('read')).toBe('Read')
    expect(modeText('read_write')).toBe('Read and write')
    expect(statusTone('attached')).toBe('running')
    expect(statusTone('outside_hours')).toBe('neutral')
    expect(statusTone('blocked')).toBe('danger')
  })
})
