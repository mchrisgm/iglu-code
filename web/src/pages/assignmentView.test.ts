import { expect, test } from 'vitest'
import type { PermissionCategory, Role } from '../api/client'
import type { AdminRole } from '../api/client'
import { adminSessions, costCentres, expiry, heldThrough, ignoredWhenScoped, missingToGive, scopeText, who } from './assignmentView'
import { endOfDay } from '../time'

const now = new Date(2026, 11, 17, 15, 30) // 17 December 2026, mid-afternoon, local time
const on = (day: number, hour = 12) => new Date(2026, 11, day, hour).toISOString()

test('says when an assignment ends, and warns in the last week', () => {
  expect(expiry(undefined, now)).toEqual({ text: 'No end date', warn: false })
  expect(expiry(on(17, 23), now)).toEqual({ text: 'Ends today', warn: true })
  expect(expiry(on(18, 1), now)).toEqual({ text: 'Ends tomorrow', warn: true })
  expect(expiry(on(20), now)).toEqual({ text: 'Ends in 3 days', warn: true })
  expect(expiry(on(24, 23), now)).toEqual({ text: 'Ends in 7 days', warn: true })
  expect(expiry(on(25, 0), now).warn).toBe(false)
  expect(expiry(on(25, 0), now).text).toMatch(/^Ends .*2026/)
  expect(expiry(on(17, 9), now).text).toMatch(/^Ended .*2026/)
  expect(expiry(on(10), now)).toEqual({ text: expiry(on(10), now).text, warn: false })
})

test('describes the part of the organisation an assignment covers', () => {
  expect(scopeText({ type: 'global' })).toBe('Whole organisation')
  expect(scopeText({ type: 'cost_centres', values: ['CC-100', 'CC-200'] })).toBe('Cost centres CC-100, CC-200')
  expect(scopeText({ type: 'cost_centres', values: ['CC-100'] })).toBe('Cost centre CC-100')
  expect(scopeText({ type: 'groups' })).toBe('No groups')
  const names = new Map([['g1', 'Desk'], ['g2', 'Night desk']])
  expect(scopeText({ type: 'groups', group_ids: ['g1'] }, names)).toBe('Group Desk')
  expect(scopeText({ type: 'groups', group_ids: ['g1', 'g2'], include_descendants: true }, names)).toBe('Groups Desk, Night desk and the groups below')
  expect(scopeText({ type: 'groups', group_ids: ['g1', 'g3'] }, names)).toBe('Groups Desk, 1 more')
  expect(scopeText({ type: 'groups', group_ids: ['g1', 'g3'] })).toBe('2 groups')
})

test('reads cost centres typed with commas, spaces or new lines, once each', () => {
  expect(costCentres(' CC-100, CC-200\nCC-100  CC-300,, ')).toEqual(['CC-100', 'CC-200', 'CC-300'])
  expect(costCentres('  ')).toEqual([])
})

test('an end date means the end of that day, here', () => {
  expect(new Date(endOfDay('2026-12-20')!).getTime()).toBe(new Date(2026, 11, 20, 23, 59, 59).getTime())
  expect(endOfDay('')).toBeUndefined()
})

test('names the permissions a scoped assignment of a role would not give', () => {
  const categories: PermissionCategory[] = [
    {
      name: 'Operations',
      permissions: [
        { name: 'ops.freeze', description: '', scopeable: false },
        { name: 'ops.live.view', description: '', scopeable: true },
        { name: 'ops.emergency_stop', description: '', scopeable: false },
      ],
    },
  ]
  const role = { effective: [{ permission: 'ops.live.view', from: ['a'] }, { permission: 'ops.freeze', from: ['a'] }, { permission: 'old.thing', from: ['a'] }] } as Role
  expect(ignoredWhenScoped(role, categories)).toEqual(['ops.freeze'])
  expect(ignoredWhenScoped(undefined, categories)).toEqual([])
})

test('names who an assignment is for', () => {
  expect(who({ principal_type: 'user', principal_id: 'u1', principal_name: 'Nina Nash' })).toBe('Nina Nash')
  expect(who({ principal_type: 'entra_group', principal_id: 'g-1', principal_name: '' })).toBe('Entra group g-1')
  expect(who({ principal_type: 'oidc_group', principal_id: '/desk', principal_name: '' })).toBe('OpenID Connect group /desk')
  expect(who({ principal_type: 'iglu_group', principal_id: 'i-1', principal_name: 'Desk' })).toBe('Group Desk')
})

test('names what the giver lacks, leaving out what a scoped assignment would not give anyway', () => {
  const categories: PermissionCategory[] = [
    {
      name: 'Operations',
      permissions: [
        { name: 'ops.freeze', description: '', scopeable: false },
        { name: 'ops.live.view', description: '', scopeable: true },
        { name: 'audit.read', description: '', scopeable: true },
      ],
    },
  ]
  const role = { effective: [{ permission: 'ops.live.view', from: ['a'] }, { permission: 'ops.freeze', from: ['a'] }, { permission: 'audit.read', from: ['a'] }] } as Role
  expect(missingToGive(role, ['ops.live.view'], false, categories)).toEqual(['ops.freeze', 'audit.read'])
  expect(missingToGive(role, ['ops.live.view'], true, categories)).toEqual(['audit.read'])
  expect(missingToGive(role, ['ops.live.view', 'audit.read'], true, categories)).toEqual([])
  expect(missingToGive(undefined, [], false, categories)).toEqual([])
})

test('says how an admin came to hold a role', () => {
  const role: AdminRole = { role: { id: 'r1', name: 'admin' }, inherits: [], principal_type: 'user', scope: { type: 'global' }, eligible: false, in_effect: true }
  expect(heldThrough(role)).toBe('Given directly')
  expect(heldThrough({ ...role, principal_type: 'entra_group', principal_id: 'g-1' })).toBe('Through Entra group g-1')
  expect(heldThrough({ ...role, principal_type: 'oidc_group', principal_id: 'Desk' })).toBe('Through OpenID Connect group Desk')
  expect(heldThrough({ ...role, principal_type: 'iglu_group', principal_id: 'i-1' })).toBe('Through a group')
  expect(heldThrough({ ...role, principal_type: 'iglu_group', principal_id: 'i-1' }, new Map([['i-1', 'Desk']]))).toBe('Through group Desk')
  expect(heldThrough({ ...role, principal_type: 'emergency_list' })).toBe('From the emergency admin list')
})

test('counts admin sessions in words', () => {
  expect(adminSessions(0)).toBe('No admin session')
  expect(adminSessions(1)).toBe('1 admin session')
  expect(adminSessions(3)).toBe('3 admin sessions')
})
