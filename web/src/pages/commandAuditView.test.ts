import { afterEach, describe, expect, it } from 'vitest'
import { setZone } from '../time'
import { clock, commandErrors, commandPath, reasonHeader, requestState, terminalName, type CommandExportRequest } from './commandAuditView'

const q = { what: 'commands' as const, user: 'u1', igloo: '', from: '2026-12-01T09:00', to: '', reason: 'Case 42: unusual traffic' }

describe('reading commands', () => {
  afterEach(() => setZone(undefined))

  it('needs someone or an igloo, a start and a reason', () => {
    expect(commandErrors(q)).toEqual({})
    expect(commandErrors({ ...q, user: '', igloo: 'i1' })).toEqual({})
    expect(Object.keys(commandErrors({ ...q, user: '', from: '', to: 'x', reason: '  because ' })).sort()).toEqual(['from', 'reason', 'to', 'user'])
    expect(commandErrors({ ...q, to: q.from }).to).toContain('after the start')
  })

  it('sends times of the firm’s clock and keeps the reason out of the address', () => {
    setZone('America/New_York')
    const path = commandPath({ ...q, to: '2026-12-02T00:00' }, 'e9')
    expect(path).toBe('/api/admin/command-audit?from=2026-12-01T14%3A00%3A00.000Z&to=2026-12-02T05%3A00%3A00.000Z&user=u1&before=e9')
    expect(commandPath({ ...q, what: 'desktops' })).toMatch(/^\/api\/admin\/command-audit\/desktops\?from=/)
    expect(reasonHeader(' Fall 42: ungewöhnlich ')).toEqual({ 'Iglu-Read-Reason': 'Fall%2042%3A%20ungew%C3%B6hnlich' })
    expect(terminalName('/dev/pts/3')).toBe('pts/3')
  })

  it('tells a place in a recording', () => {
    expect([0, 999, 65_000, 3_725_400, -5].map(clock)).toEqual(['0:00', '0:00', '1:05', '1:02:05', '0:00'])
  })

  it('says where a request stands', () => {
    const r = { id: 'r', subject: { id: 'a', name: 'Alice' }, requested_by: { id: 'b', name: 'Rita' }, reason: '', comment: '', created_at: '2026-12-01T09:00:00Z' }
    const at = { decided_at: '2026-12-02T09:00:00Z', decided_by_name: 'Gina Gray', valid_until: '2026-12-09T09:00:00Z' }
    const states = (['waiting', 'approved', 'declined', 'used', 'expired'] as const).map((status) => requestState({ ...r, ...at, status } as CommandExportRequest))
    expect(states.map((s) => s.word)).toEqual(['Waiting', 'Agreed', 'Declined', 'Exported', 'Expired'])
    expect(states[1].text).toContain('until')
    expect(requestState({ ...r, status: 'declined', decided_at: at.decided_at } as CommandExportRequest).text).toContain('A command auditor declined')
  })
})
