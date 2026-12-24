import { expect, it } from 'vitest'
import type { SignInFindings } from '../api/client'
import { signInFacts, signInWarnings } from './signInTestView'

const good: SignInFindings = {
  subject: '00u1',
  login: 'alice@firm.example',
  refresh_token: true,
  refreshed: true,
  refresh_lasts_seconds: 90 * 86_400,
  authenticated_at: '2026-12-24T17:00:00Z',
  signed_in_again: true,
  groups: ['Everyone', 'iglu-admins'],
  groups_total: 2,
  groups_cut: false,
}

it('lists what the provider sent and leaves out what it did not', () => {
  const facts = new Map(signInFacts(good))
  expect(facts.get('Sign-in name')).toBe('alice@firm.example')
  expect(facts.get('Refresh token')).toBe('Arrived and worked. Lasts 90 days')
  expect(facts.get('Groups')).toBe('2: Everyone, iglu-admins')
  expect(facts.get('Email')).toBe('None that the provider says is verified')
  expect(facts.has('Department')).toBe(false)
  expect(new Map(signInFacts({ ...good, groups_total: 120 })).get('Groups')).toBe('120: Everyone, iglu-admins, and 118 more')
})

it('shows the SCIM record of whoever tested', () => {
  const found = { ...good, record: { found: true, user_name: 'alice@firm.example', active: true, groups: ['Analysts'], groups_total: 1 } }
  const facts = new Map(signInFacts(found))
  expect(facts.get('Groups in the token')).toBe('2: Everyone, iglu-admins')
  expect(facts.get('SCIM record')).toBe('Found: alice@firm.example')
  expect(facts.get('Groups in SCIM')).toBe('1: Analysts')
  expect(signInWarnings(found)).toEqual([])
  expect(signInWarnings({ ...found, record: { ...found.record, active: false } })[0]).toContain('not active')
  const none = { ...good, record: { found: false, groups: [], groups_total: 0 } }
  expect(new Map(signInFacts(none)).get('SCIM record')).toBe('Not found')
  expect(new Map(signInFacts(none)).has('Groups in SCIM')).toBe(false)
  expect(signInWarnings(none)[0]).toContain('no record that matches you')
})

it('warns of what would fail later', () => {
  expect(signInWarnings(good)).toEqual([])
  const short = signInWarnings({ ...good, refresh_token: false, refreshed: false, signed_in_again: false, groups_cut: true })
  expect(short).toHaveLength(3)
  expect(short[0]).toContain('offline_access')
  expect(signInWarnings({ ...good, refreshed: false, refresh_problem: 'The provider refused it.' })[0]).toContain('The provider refused it.')
  expect(signInWarnings({ ...good, refresh_lasts_seconds: 3600 })[0]).toContain('lasts 1 hour')
  // A sign-in that did not work has its one problem and nothing else to say.
  expect(signInWarnings({ ...good, problem: 'No.', refresh_token: false })).toEqual([])
})
