import { describe, expect, it } from 'vitest'
import { aboutText, closedText, type ProblemReport } from './problemView'

const r = (over: Partial<ProblemReport> = {}): ProblemReport => ({ id: 'p1', user: { id: 'u1', name: 'Bob Brown' }, igloo_name: 'risk-model', description: 'It is slow', status: 'open', created_at: '2026-12-23T10:00:00Z', ...over })

describe('problem reports', () => {
  it('says what a report is about', () => {
    expect(aboutText(r())).toBe('risk-model')
    expect(aboutText(r({ igloo_name: '' }))).toBe('Iglu')
  })
  it('says who closed it', () => {
    expect(closedText(r())).toBe('')
    expect(closedText(r({ status: 'closed', closed_by: 'Jane Jones' }))).toBe('Closed by Jane Jones')
    expect(closedText(r({ status: 'closed', ticket: { provider: 'jira_cloud', number: 'OPS-12', pending: false, decides: false } }))).toBe('Closed with its ticket')
    expect(closedText(r({ status: 'closed' }))).toBe('Closed')
  })
})
