import { expect, test } from 'vitest'
import type { Group, GroupImportRow, GroupMember } from '../api/client'
import { addedText, groupMatches, importAdds, importOutcome, linkName, memberCount, memberSources, reasonOK } from './groupView'

const member = (over: Partial<GroupMember>): GroupMember => ({ user: { id: 'u', name: 'Bob Brown' }, direct: false, via: [], inherited: [], ...over })
const now = new Date(2026, 11, 18, 12)

test('says every way a person is in a group', () => {
  expect(memberSources(member({ direct: true }), now)).toEqual(['Added by hand'])
  expect(memberSources(member({ direct: true, added_by: 'Carol Clark', expires_at: new Date(2026, 11, 20, 23).toISOString() }), now)).toEqual([
    'Added by Carol Clark, ends in 2 days',
  ])
  expect(
    memberSources(member({ via: [{ provider: 'microsoft', ref: 'abc', name: 'Quant Devs' }, { provider: 'github', ref: '42', name: '' }], inherited: [{ id: 'g', name: 'Night desk' }] }), now),
  ).toEqual(['Through Entra group Quant Devs', 'Through GitHub team 42', 'In Night desk, below this group'])
})

test('names a link by its name, or its id when it has none', () => {
  expect(linkName({ provider: 'microsoft', ref: 'abc', name: 'Quant Devs' })).toBe('Entra group Quant Devs')
  expect(linkName({ provider: 'github', ref: '42', name: '' })).toBe('GitHub team 42')
  expect(linkName({ provider: 'oidc', ref: '/desk', name: '' })).toBe('OpenID Connect group /desk')
})

test('finds groups by part of their name or cost centre, whatever the case', () => {
  const g = { id: 'g', name: 'Quant Research', cost_centre: 'CC-100' } as Group
  expect(groupMatches(g, '')).toBe(true)
  expect(groupMatches(g, ' quant ')).toBe(true)
  expect(groupMatches(g, 'cc-1')).toBe(true)
  expect(groupMatches(g, 'trading')).toBe(false)
})

const row = (status: GroupImportRow['status'], name?: string): GroupImportRow => ({ input: 'x@firm.example', status, user: name ? { id: 'u', name } : undefined })

test('says what an import will do with each entry', () => {
  expect(importOutcome(row('ok', 'Bob Brown'))).toBe('Will add Bob Brown')
  expect(importOutcome(row('already_member', 'Bob Brown'))).toBe('Bob Brown is a member already; gets the new end date')
  expect(importOutcome(row('duplicate', 'Bob Brown'))).toBe('Skipped: Bob Brown is named earlier in the list')
  expect(importOutcome(row('not_found'))).toBe('Skipped: nobody who has signed in to Iglu matches')
  expect(importOutcome(row('ambiguous'))).toBe('Skipped: matches more than one person')
})

test('says a group’s member number with those not signed in', () => {
  expect(memberCount(1, 0)).toBe('1 member')
  expect(memberCount(4, 2)).toBe('4 members (2 not signed in yet)')
})

test('counts the people an import adds', () => {
  expect(importAdds([row('ok', 'A'), row('already_member', 'B'), row('duplicate', 'A'), row('not_found'), row('ambiguous')])).toBe(2)
  expect(importAdds([])).toBe(0)
})

test('says who is invited because they have not signed in yet', () => {
  expect(importOutcome(row('will_invite'))).toMatch(/^Will invite .*: they have not signed in yet/)
  expect(importOutcome({ ...row('cannot_invite'), message: 'Across a barrier.' })).toBe('Skipped: Across a barrier.')
  expect(importAdds([row('will_invite'), row('cannot_invite')])).toBe(1)
  expect(addedText(2, 0)).toBe('Added 2 people.')
  expect(addedText(0, 1)).toBe('Invited 1 person, who joins at their first sign-in.')
})

test('takes an override reason of 10 to 500 characters', () => {
  expect(reasonOK('  too short ')).toBe(false)
  expect(reasonOK('Moving desks next week')).toBe(true)
  expect(reasonOK('x'.repeat(501))).toBe(false)
})
