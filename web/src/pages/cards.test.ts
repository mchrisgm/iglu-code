import { describe, expect, it } from 'vitest'
import { chipReach, pendingItems, sectionsOf, vulnText } from './iglooView'

describe('dashboard cards', () => {
  it('sorts igloos into running, saved, archived and quarantined, leaving out empty ones', () => {
    const got = sectionsOf([{ status: 'saved' }, { status: 'starting' }, { status: 'archived' }, { status: 'stopped' }, { status: 'quarantined' }])
    expect(got.map((s) => [s.name, s.igloos.map((i) => i.status)])).toEqual([
      ['Running', ['starting']],
      ['Saved', ['saved', 'stopped']],
      ['Archived', ['archived']],
      ['Quarantined', ['quarantined']],
    ])
  })

  it('says what a template scan found', () => {
    expect(vulnText({ critical: 1, high: 2 })).toBe('Template has 1 critical and 2 high vulnerabilities')
    expect(vulnText({ critical: 0, high: 1 })).toBe('Template has 1 high vulnerability')
  })

  it('says who may open a site', () => {
    const chip = (exposure: string, include_collaborators = false) => chipReach({ exposure, include_collaborators })
    expect([chip('private'), chip('private', true), chip('iglu_users'), chip('firm')]).toEqual(['only you', 'you and your project', 'people you name', 'everyone at the firm'])
  })

  it('lists what waits for the person', () => {
    const now = new Date('2026-12-22T09:00:00Z')
    expect(pendingItems(2, [], now)).toEqual([{ to: '/approvals', text: '2 approvals waiting' }])
    expect(pendingItems(1, ['2027-01-30', '2026-12-25'], now)).toEqual([
      { to: '/approvals', text: '1 approval waiting' },
      { to: '/reviews', text: expect.stringMatching(/^Access review .*(due|overdue)/i) },
    ])
    expect(pendingItems(0, [], now)).toEqual([])
  })
})
