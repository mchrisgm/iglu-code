import { expect, test } from 'vitest'
import type { PermissionCategory, Role } from '../api/client'
import { permissionGroups, summary } from './roleView'

const categories: PermissionCategory[] = [
  { name: 'System', permissions: [{ name: 'system.read', description: 'see system status', scopeable: true }] },
  { name: 'Users', permissions: [{ name: 'users.merge', description: 'merge two users', scopeable: false }] },
  {
    name: 'Igloos',
    permissions: [
      { name: 'igloos.control', description: 'start and stop any igloo', scopeable: true },
      { name: 'igloos.quarantine', description: 'quarantine an igloo', scopeable: true },
    ],
  },
]

const security: Role = {
  id: '1',
  name: 'security',
  description: '',
  builtin: true,
  version: 1,
  permissions: ['igloos.quarantine'],
  parents: [{ id: '2', name: 'helpdesk' }],
  effective: [
    { permission: 'igloos.control', from: ['helpdesk'] },
    { permission: 'igloos.quarantine', from: ['security'] },
    { permission: 'system.read', from: ['helpdesk', 'viewer'] },
  ],
}

test('groups what a role gives by category, in catalogue order, and says where each comes from', () => {
  expect(permissionGroups(categories, security)).toEqual([
    { category: 'System', rows: [{ name: 'system.read', description: 'See system status', source: 'Inherited from helpdesk and viewer' }] },
    {
      category: 'Igloos',
      rows: [
        { name: 'igloos.control', description: 'Start and stop any igloo', source: 'Inherited from helpdesk' },
        { name: 'igloos.quarantine', description: 'Quarantine an igloo', source: 'Own' },
      ],
    },
  ])
})

test('a permission the role holds itself is its own even when a parent holds it too', () => {
  const role = { ...security, effective: [{ permission: 'system.read', from: ['helpdesk', 'security'] }] }
  expect(permissionGroups(categories, role)[0].rows[0].source).toBe('Own')
})

test('a permission missing from the catalogue is still listed, last', () => {
  const role = { ...security, effective: [{ permission: 'old.thing', from: ['security'] }] }
  expect(permissionGroups(categories, role)).toEqual([{ category: 'Other', rows: [{ name: 'old.thing', description: '', source: 'Own' }] }])
})

test('sums up how much a role gives and how much of it is inherited', () => {
  expect(summary(security)).toBe('3 permissions, 2 inherited')
  expect(summary({ ...security, effective: [{ permission: 'system.read', from: ['security'] }] })).toBe('1 permission')
  expect(summary({ ...security, effective: [] })).toBe('No permissions')
})
