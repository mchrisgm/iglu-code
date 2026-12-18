import { expect, test } from 'vitest'
import type { Group, GroupMember } from '../api/client'
import { groupMatches, linkName, memberSources } from './groupView'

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
})

test('finds groups by part of their name or cost centre, whatever the case', () => {
  const g = { id: 'g', name: 'Quant Research', cost_centre: 'CC-100' } as Group
  expect(groupMatches(g, '')).toBe(true)
  expect(groupMatches(g, ' quant ')).toBe(true)
  expect(groupMatches(g, 'cc-1')).toBe(true)
  expect(groupMatches(g, 'trading')).toBe(false)
})
