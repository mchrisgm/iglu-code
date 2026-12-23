import { describe, expect, it } from 'vitest'
import { guestBadge, guestText, invitedText, lengths, lengthText, opening, problemsOf, roleHelp, usualLength, yourPart, type CollabGuest, type CollabSession, type InviteDraft } from './collabView'

const guest = (over: Partial<CollabGuest> = {}): CollabGuest => ({ user_id: 'b', name: 'Ben', role: 'pair', invited_role: 'pair', terminal: false, joined: true, blocked: false, ends_at: '2027-01-01T12:00:00Z', ...over })
const draft = (over: Partial<InviteDraft> = {}): InviteDraft => ({ people: [], role: 'watch', minutes: 60, reason: '', ...over })
const near = { id: 'b', name: 'Ben', outside: false }
const far = { id: 'z', name: 'Zoe', outside: true }

describe('collabView', () => {
  it('offers lengths up to what the policies allow', () => {
    expect(lengths(240)).toEqual([30, 60, 120, 240])
    expect(lengths(45)).toEqual([30, 45])
    expect(lengths(10)).toEqual([10])
    expect([usualLength(240), usualLength(20)]).toEqual([60, 20])
    expect([1, 30, 60, 90, 121, 240].map(lengthText)).toEqual(['1 minute', '30 minutes', '1 hour', '1 hour 30 minutes', '2 hours 1 minute', '4 hours'])
  })

  it('says where a guest is and what they may do', () => {
    expect([guestBadge(guest()).label, guestBadge(guest({ joined: false })).label, guestBadge(guest({ blocked: true })).label, guestBadge(guest({ role: 'off' })).label]).toEqual(['Here', 'Invited', 'Kept out', 'Kept out'])
    expect([guestText(guest()), guestText(guest({ terminal: true })), guestText(guest({ role: 'watch', invited_role: 'watch' }))]).toEqual(['Pair', 'Pair, with a terminal', 'Watch'])
    expect(guestText(guest({ role: 'watch' }))).toContain('no longer let guests work')
    expect(guestText(guest({ blocked: true }))).toContain('keep them out')
  })

  it('asks for a reason only when an invitation waits', () => {
    expect(problemsOf(draft(), true)).toEqual({ user_ids: 'Choose a person.' })
    expect(problemsOf(draft({ people: [near] }), true)).toEqual({})
    expect(problemsOf(draft({ people: [near, far] }), false)).toEqual({})
    expect(problemsOf(draft({ people: [near, far], reason: ' ' }), true)).toHaveProperty('reason')
  })

  it('tells who was invited and who waits', () => {
    expect(invitedText(draft({ people: [near] }), true)).toBe('Invited Ben, who has been told.')
    expect(invitedText(draft({ people: [near, far] }), false)).toBe('Invited Ben and Zoe, who have been told.')
    expect(invitedText(draft({ people: [near, far] }), true)).toBe('Invited Ben, who has been told. The invitation of Zoe waits for approval, because they are in none of your groups.')
  })

  it('knows where each app opens', () => {
    const x = { id: 's1', igloo_id: 'i1', owner: { id: 'a', name: 'Anna' }, you: guest() } as CollabSession
    expect(['vscode', 'terminal', 'desktop', 'files'].map((a) => opening(a, x))).toEqual([
      { text: 'Open VS Code', to: '/api/igloos/i1/open?app=vscode' },
      { text: 'Open a terminal', to: '/api/igloos/i1/open?app=terminal' },
      { text: 'Open the desktop', to: '/desktop/i1' },
      { text: 'Look at the files', to: '/shared/s1' },
    ])
    expect(yourPart(x)).toBe('You can work in the igloo with Anna, in the editors. Terminals are closed to guests.')
    const desktop = { ...x, apps: ['desktop'] } as CollabSession
    expect(yourPart(desktop)).toContain('change nothing')
    expect(yourPart({ ...desktop, you: guest({ terminal: true }) })).toContain('mouse and keyboard')
    expect(roleHelp('pair', false, true)).toContain('touch nothing')
    expect(roleHelp('pair', true, false)).toContain('a terminal of their own')
    expect(yourPart({ ...x, you: guest({ blocked: true }) })).toContain('keep you out')
  })
})
