import { describe, expect, it } from 'vitest'
import type { PendingUser } from '../api/client'
import { briefValue, directoryBadge, importBadge, inviteBodyOf, inviteDraftOf, inviteMessage, tutorialsOf } from './pendingView'

describe('pending users', () => {
  it('says what the directory found', () => {
    expect(directoryBadge({ lookup: 'found', display_name: 'Jane Doe', department: 'Risk' })).toEqual({ tone: 'success', text: 'Found in directory: Jane Doe, Risk' })
    expect(directoryBadge({ lookup: 'not_found', display_name: '', department: '' }).tone).toBe('running')
    expect(directoryBadge({ lookup: 'not_found', display_name: '', department: '' }).text).toBe('Not found yet')
    expect(directoryBadge({ lookup: '', display_name: '', department: '' }).text).toBe('Not found yet')
    expect(directoryBadge({ lookup: 'failed', display_name: '', department: '' }).tone).toBe('danger')
  })

  it('shows each import row as found, not found yet or a conflict', () => {
    expect(importBadge({ status: 'ok', lookup: 'found', display_name: 'Sam Singh', department: 'Risk' }).text).toBe('Found in directory: Sam Singh, Risk')
    expect(importBadge({ status: 'ok', lookup: 'not_found' }).text).toBe('Not found yet')
    expect(importBadge({ status: 'error' })).toEqual({ tone: 'danger', text: 'Conflict' })
  })

  it('writes an invite message with the sign-in and the welcome note', () => {
    const text = inviteMessage({ email: 'sam@firm.example', github_login: '', welcome_note: 'Welcome, Sam.', active_from: '2027-01-06' }, 'https://iglu.firm.example')
    expect(text).toContain('https://iglu.firm.example')
    expect(text).toContain('Microsoft account, sam@firm.example')
    expect(text).toContain('Your access starts on')
    expect(text.endsWith('Welcome, Sam.')).toBe(true)
    expect(inviteMessage({ email: 'h@x.example', github_login: 'hugo-hale', welcome_note: '', active_from: undefined }, 'https://i')).toContain('GitHub as hugo-hale')
  })

  it('sends only what was filled in', () => {
    const d = { ...inviteDraftOf(), email: ' tess@firm.example ', expiresOn: '2027-03-31', groups: [{ group_id: 'g1' }], roles: [{ role_id: 'r1', scope: { type: 'global' as const } }] }
    expect(inviteBodyOf(d)).toEqual({
      email: 'tess@firm.example',
      github_login: undefined,
      persona: undefined,
      welcome_note: undefined,
      note: undefined,
      active_from: undefined,
      expires_at: '2027-03-31T23:59:59Z',
      groups: [{ group_id: 'g1' }],
      roles: [{ role_id: 'r1', scope: { type: 'global' } }],
    })
  })

  it('keeps each role’s scope through an edit, and reads typed cost centres', () => {
    const scope = { type: 'groups' as const, group_ids: ['g1'], include_descendants: true }
    const d = inviteDraftOf({ email: 'a@firm.example', groups: [], roles: [{ role_id: 'r1', scope }] } as unknown as PendingUser)
    expect(inviteBodyOf(d).roles).toEqual([{ role_id: 'r1', scope }])
    const typed = { ...d, roles: [{ role_id: 'r2', scope: { type: 'cost_centres' as const }, centres: 'CC-1, CC-2' }] }
    expect(inviteBodyOf(typed).roles).toEqual([{ role_id: 'r2', scope: { type: 'cost_centres', values: ['CC-1', 'CC-2'] } }])
  })

  it('keeps each membership’s end date through an edit', () => {
    const groups = [{ group_id: 'g1', group_name: 'Analysts', expires_at: '2027-06-30T16:00:00Z' }, { group_id: 'g2' }]
    const d = inviteDraftOf({ email: 'a@firm.example', groups, roles: [] } as unknown as PendingUser)
    expect(inviteBodyOf(d).groups).toEqual([{ group_id: 'g1', expires_at: '2027-06-30T16:00:00Z' }, { group_id: 'g2', expires_at: undefined }])
  })
})

describe('tutorialsOf', () => {
  it('trims, lowercases and drops blanks and repeats', () => {
    expect(tutorialsOf(' Jupyter-Basics, ,data-tour,jupyter-basics')).toEqual(['jupyter-basics', 'data-tour'])
  })
})

describe('briefValue', () => {
  it('says values in a few words', () => {
    expect(briefValue(true)).toBe('On')
    expect(briefValue([])).toBe('None')
    expect(briefValue(['a', 'b'])).toBe('a, b')
    expect(briefValue(4)).toBe('4')
    expect(briefValue('')).toBe('Not set')
  })
})
