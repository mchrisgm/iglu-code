import { describe, expect, it } from 'vitest'
import type { TemplateVersion } from '../api/client'
import { byTemplate, changesFrom, findings, serious, severityText } from './templateView'

const none = { critical: 0, high: 0, medium: 0, low: 0, unknown: 0 }
const version = (id: string, v: string, extra: Partial<TemplateVersion> = {}): TemplateVersion => ({
  id, version: v, name: id === 'base' ? 'Base' : 'Python data', description: '', flavour: id, status: 'current', vmid: 9000,
  built_at: '2026-12-01T00:00:00Z', agent_version: '0.1.0', igloos: 0, kind: 'lxc', gpu_driver: '', ...extra,
})

describe('byTemplate', () => {
  it('keeps the server order and names each group by its newest version', () => {
    const groups = byTemplate([version('base', '2026.12.1', { name: 'Base 2' }), version('base', '2026.11.1'), version('python-data', '2026.12.1')])
    expect(groups.map((g) => [g.id, g.name, g.versions.map((v) => v.version)])).toEqual([
      ['base', 'Base 2', ['2026.12.1', '2026.11.1']],
      ['python-data', 'Python data', ['2026.12.1']],
    ])
  })
})

describe('findings', () => {
  it('says when there is no scan', () => {
    expect(findings(version('base', '1'))).toBe('Not scanned yet')
  })
  it('lists counts worst first, skips zeros and notes fixable ones', () => {
    const v = version('base', '1', { vulnerabilities: { scanner: 'trivy', counts: { ...none, low: 4, critical: 2 }, fixable: { ...none, critical: 1 }, top: [] } })
    expect(findings(v)).toBe('2 critical (1 fixable), 4 low')
    expect(serious(v)).toBe(true)
  })
  it('says a clean scan found nothing', () => {
    const v = version('base', '1', { vulnerabilities: { scanner: 'grype', counts: none, fixable: none, top: [] } })
    expect(findings(v)).toBe('No known vulnerabilities')
    expect(serious(v)).toBe(false)
  })
})

describe('changesFrom', () => {
  it('offers the other two statuses', () => {
    expect(changesFrom('deprecated')).toEqual(['current', 'blocked'])
  })
})

describe('severityText', () => {
  it('says counts without fixable ones, as the dialog shows them', () => {
    expect(severityText({ ...none, high: 2, low: 5 })).toBe('2 high, 5 low')
  })
})
