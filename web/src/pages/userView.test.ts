import { expect, test } from 'vitest'
import type { AdminUser } from '../api/client'
import { about, mergedNotice, standing, usersPath } from './userView'

const user = (over: Partial<AdminUser>): AdminUser => ({ id: 'u', name: 'Bob Brown', status: 'active', accounts: [], can_suspend: false, can_merge: false, saved_definitions: 0, ...over })

test('what the list says about a person leaves out what Iglu does not know', () => {
  expect(about(user({ job_title: 'Analyst', department: 'Research', cost_centre: 'CC-100' }))).toBe('Analyst, Research, cost centre CC-100')
  expect(about(user({ department: 'Research' }))).toBe('Research')
  expect(about(user({ cost_centre: 'CC-100' }))).toBe('Cost centre CC-100')
  expect(about(user({}))).toBe('')
})

test('the list is asked for with the search and the status, and neither when empty', () => {
  expect(usersPath('', '')).toBe('/api/admin/users')
  expect(usersPath('  bob & co ', '')).toBe('/api/admin/users?q=bob+%26+co')
  expect(usersPath('', 'suspended')).toBe('/api/admin/users?status=suspended')
  expect(usersPath('b', 'active')).toBe('/api/admin/users?q=b&status=active')
})

test('a suspended person says who suspended them, and a merged one whom they were merged into', () => {
  expect(standing(user({}))).toBe('')
  expect(standing(user({ status: 'suspended', suspended_by: 'provider' }))).toBe('Suspended by a sign-in provider')
  expect(standing(user({ status: 'suspended', suspended_by: 'directory' }))).toBe('Suspended by the SCIM directory')
  expect(standing(user({ status: 'suspended', suspended_by: 'person' }))).toBe('Suspended by a person')
  expect(standing(user({ status: 'suspended', suspended_by: 'merged', merged_into: 'Dave Diaz' }))).toBe('Merged into Dave Diaz')
  expect(standing(user({ status: 'suspended', suspended_by: 'merged' }))).toBe('Merged into someone else')
})

test('after a merge the notice names both people and every igloo that was renamed', () => {
  expect(mergedNotice('Hugo Hale', 'Dave Diaz', [])).toBe('Hugo Hale is merged into Dave Diaz.')
  expect(mergedNotice('Hugo Hale', 'Dave Diaz', [{ from: 'notes', to: 'notes-2' }])).toBe(
    'Hugo Hale is merged into Dave Diaz. Dave Diaz already had an igloo by the same name, so notes is now notes-2.',
  )
  expect(mergedNotice('Hugo Hale', 'Dave Diaz', [{ from: 'a', to: 'a-2' }, { from: 'b', to: 'b-2' }])).toBe(
    'Hugo Hale is merged into Dave Diaz. Dave Diaz already had igloos by the same names, so a is now a-2, b is now b-2.',
  )
})
