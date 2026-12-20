import { describe, expect, it } from 'vitest'
import type { EgressSet } from '../api/client'
import { domainsFrom, draftOf, idFrom, keptSet, reviewState } from './egressSetView'

const set: EgressSet = {
  id: 'python-docs', name: 'Python docs', description: 'Manuals', domains: ['docs.python.org', '*.readthedocs.io'],
  owner: { id: '00000000-0000-0000-0000-000000000001', name: 'Olga' }, review_due: '2027-06-30', version: 3, updated_at: '2026-12-01T00:00:00Z',
}

describe('domainsFrom', () => {
  it('splits on commas, spaces and new lines and drops empties', () => {
    expect(domainsFrom(' docs.python.org,\n*.readthedocs.io  git.example.com:8443,, ')).toEqual(['docs.python.org', '*.readthedocs.io', 'git.example.com:8443'])
  })
})

describe('idFrom', () => {
  it('makes a slug from a name', () => {
    expect(idFrom('  Python Docs (3.x)! ')).toBe('python-docs-3-x')
    expect(idFrom('---')).toBe('')
  })
})

describe('draftOf', () => {
  it('starts a new set owned by the person making it, reviewed in a year', () => {
    expect(draftOf(undefined, { id: 'me', name: 'Me' }, new Date('2026-12-19T10:00:00Z'))).toEqual({
      id: '', name: '', description: '', domains: '', owner: { id: 'me', name: 'Me' }, review_due: '2027-12-19',
    })
  })
  it('copies a set, with its domains one per line', () => {
    expect(draftOf(set, { id: 'me', name: 'Me' })).toEqual({
      id: 'python-docs', name: 'Python docs', description: 'Manuals', domains: 'docs.python.org\n*.readthedocs.io', owner: set.owner, review_due: '2027-06-30',
    })
  })
})

describe('reviewState', () => {
  const today = new Date('2026-12-19T10:00:00Z')
  it('says when a review is overdue or near', () => {
    expect(reviewState('2026-12-18', today)).toBe('overdue')
    expect(reviewState('2027-01-10', today)).toBe('soon')
    expect(reviewState('2027-06-30', today)).toBe('ok')
  })
})

describe('keptSet', () => {
  it('gives back a draft kept across a sign-in', () => {
    const draft = draftOf(set, { id: 'x', name: 'Me' })
    expect(keptSet(JSON.parse(JSON.stringify(draft)))).toEqual(draft)
  })
  it('refuses anything else', () => {
    expect(keptSet(undefined)).toBeUndefined()
    expect(keptSet({ name: 'x' })).toBeUndefined()
    expect(keptSet({ ...draftOf(set, { id: 'x', name: 'Me' }), domains: ['a'] })).toBeUndefined()
  })
})
