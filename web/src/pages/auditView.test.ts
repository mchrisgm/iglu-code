import { describe, expect, it } from 'vitest'
import { auditPath, detailLines, filterFrom, outcomeTone } from './auditView'

describe('auditPath', () => {
  it('sends only the filters that are set, trimmed', () => {
    const f = filterFrom(new URLSearchParams('action=+role.+&q=&outcome=denied'))
    expect(auditPath('/api/admin/audit', f)).toBe('/api/admin/audit?action=role.&outcome=denied')
  })

  it('turns local days into a range that includes the whole last day', () => {
    const f = filterFrom(new URLSearchParams('from=2026-03-01&to=2026-03-02'))
    const params = new URL(auditPath('/api/admin/audit', f), 'http://x').searchParams
    expect(params.get('from')).toBe(new Date(2026, 2, 1).toISOString())
    expect(params.get('to')).toBe(new Date(2026, 2, 3).toISOString())
  })

  it('adds paging and the export format when given', () => {
    expect(auditPath('/api/admin/audit', filterFrom(new URLSearchParams()), { before: 42 })).toBe('/api/admin/audit?before=42')
    expect(auditPath('/api/admin/audit/export', filterFrom(new URLSearchParams('target_type=group')), { format: 'csv' })).toBe(
      '/api/admin/audit/export?target_type=group&format=csv',
    )
  })

  it('ignores names it does not know and malformed days', () => {
    expect(auditPath('/api/admin/audit', filterFrom(new URLSearchParams('evil=1&from=yesterday')))).toBe('/api/admin/audit')
  })
})

describe('detailLines', () => {
  it('lists each detail, with objects written as JSON', () => {
    expect(detailLines({ role: 'Helpdesk', before: { cores: 4 }, count: 3, ok: true })).toEqual([
      ['role', 'Helpdesk'],
      ['before', '{"cores":4}'],
      ['count', '3'],
      ['ok', 'true'],
    ])
  })
})

describe('outcomeTone', () => {
  it('marks refusals and failures as danger', () => {
    expect(outcomeTone('success')).toBe('neutral')
    expect(outcomeTone('denied')).toBe('danger')
    expect(outcomeTone('failure')).toBe('danger')
  })
})
