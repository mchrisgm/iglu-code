import { expect, it } from 'vitest'
import type { HeldWay } from '../api/client'
import { companyName, endedMessage, givenTo, groupsRefreshed, hours, inheritedFrom, isActivation, permissionCount, profileNotice, pushNotice, roleActivated } from './profileCopy'

it('says how many other sessions were signed out', () => {
  expect(endedMessage(0)).toBe('No other sessions were signed in.')
  expect(endedMessage(1)).toBe('1 other session signed out.')
  expect(endedMessage(2)).toBe('2 other sessions signed out.')
  expect(endedMessage(11)).toBe('11 other sessions signed out.')
})



const notice = (query: string) => profileNotice(new URLSearchParams(query))

it('says what happened to pushing to Azure DevOps in fixed words', () => {
  const push = (query: string) => pushNotice(new URLSearchParams(query))
  expect(push('push_linked=1')).toEqual({ tone: 'ok', text: 'Igloos can now push to Azure DevOps as you.' })
  expect(push('push_unlinked=1')?.text).toContain('still clone and fetch')
  expect(push('push_error=other_account')?.text).toContain('different Microsoft account')
  expect(push('push_error=<b>hi</b>')).toEqual({ tone: 'error', text: 'Allowing pushes didn’t complete. Try again.' })
  expect(push('linked=github')).toBeUndefined()
})

it('turns a result code in the address into fixed words', () => {
  expect(notice('linked=github')).toEqual({ tone: 'ok', text: 'GitHub linked. You can sign in with either account.' })
  expect(notice('unlinked=microsoft')).toEqual({ tone: 'ok', text: 'Microsoft unlinked.' })
  expect(notice('link_error=taken')?.tone).toBe('error')
  expect(notice('link_error=taken')?.text).toContain('belongs to someone else')
  expect(notice('link_error=already')?.text).toContain('Unlink it first')
  expect(notice('link_error=denied')?.text).toContain('doesn’t have access')
  expect(notice('link_error=failed')?.text).toBe('Linking didn’t complete. Try again.')
})

it('never shows text from the address', () => {
  expect(notice('link_error=%3Cb%3Epwned%3C%2Fb%3E')?.text).toBe('Linking didn’t complete. Try again.')
  expect(notice('linked=%3Cb%3Epwned')).toBeUndefined()
  expect(notice('unlinked=okta')).toBeUndefined()
  expect(notice('')).toBeUndefined()
})

it('knows from the address that the groups were just checked, and nothing else', () => {
  expect(groupsRefreshed(new URLSearchParams('groups=refreshed'))).toBe(true)
  expect(groupsRefreshed(new URLSearchParams('groups=%3Cb%3E'))).toBe(false)
  expect(groupsRefreshed(new URLSearchParams('linked=github'))).toBe(false)
})

it('counts hours in words', () => {
  expect(hours(1)).toBe('1 hour')
  expect(hours(4)).toBe('4 hours')
})

it('knows from the address that a role was just activated, and nothing else', () => {
  expect(roleActivated(new URLSearchParams('role=activated'))).toBe(true)
  expect(roleActivated(new URLSearchParams('role=%3Cb%3E'))).toBe(false)
  expect(roleActivated(new URLSearchParams('groups=refreshed'))).toBe(false)
})

it('takes back only an activation it kept itself across a sign-in', () => {
  expect(isActivation({ assignmentId: 'a1', reason: 'On call', hours: 2 })).toBe(true)
  expect(isActivation({ assignmentId: 'a1', reason: 'On call', hours: '2' })).toBe(false)
  expect(isActivation({ assignmentId: 7, reason: 'On call', hours: 2 })).toBe(false)
  expect(isActivation({ roleId: 'r1' })).toBe(false)
  expect(isActivation(undefined)).toBe(false)
})

it('says who a role was given to and what it was inherited from', () => {
  const way: HeldWay = { role: 'admin', from: ['admin'], principal_type: 'user', scope: { type: 'global' }, how: '' }
  expect(givenTo(way)).toBe('Given to you')
  expect(givenTo({ ...way, principal_type: 'entra_group', principal_id: 'g-1' })).toBe('Given to Entra group g-1')
  expect(givenTo({ ...way, principal_type: 'oidc_group', principal_id: 'Desk' })).toBe('Given to OpenID Connect group Desk')
  expect(givenTo({ ...way, principal_type: 'iglu_group', principal_id: 'analysts' })).toBe('Given to group analysts')
  expect(givenTo({ ...way, principal_type: 'iglu_group', principal_id: 'g-2', principal_name: 'Desk' })).toBe('Given to group Desk')
  expect(givenTo({ ...way, principal_type: 'emergency_list' })).toBe('From the emergency admin list')
  expect(inheritedFrom(way)).toEqual([])
  expect(inheritedFrom({ ...way, from: ['helpdesk', 'viewer'] })).toEqual(['helpdesk', 'viewer'])
  expect(inheritedFrom({ ...way, from: ['admin', 'helpdesk'] })).toEqual(['helpdesk'])
})

it('counts the permissions in a category', () => {
  expect(permissionCount(1)).toBe('1 permission')
  expect(permissionCount(12)).toBe('12 permissions')
})

it('the company sign-in goes by the name people know', () => {
  expect(companyName({ company_provider: 'microsoft', oidc_name: 'Firm account' })).toBe('Microsoft')
  expect(companyName({ company_provider: 'oidc', oidc_name: 'Firm account' })).toBe('Firm account')
})
