import { expect, test } from 'vitest'
import type { AdminUser } from '../api/client'
import { about, usersPath } from './userView'

const user = (over: Partial<AdminUser>): AdminUser => ({ id: 'u', name: 'Bob Brown', status: 'active', accounts: [], can_suspend: false, ...over })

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
