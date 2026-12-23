import { describe, expect, it } from 'vitest'
import type { Barrier, BarrierEvent } from '../api/client'
import { attempt, crossingBadge, crossingWords, daysProblem, draftOf, draftProblems, suspendedPeople, suspensionTitle } from './barrierView'

const barrier: Barrier = {
  id: 'b1',
  name: 'Research and Trading',
  description: '',
  mode: 'block',
  enabled: false,
  owner: { id: 'q', name: 'Quinn Quist' },
  side_a: [{ id: 'r', name: 'Research' }],
  side_b: [{ id: 't', name: 'Trading' }],
  version: 3,
  updated_at: '2026-12-20T00:00:00Z',
}

describe('barrier drafts', () => {
  it('starts a new barrier owned by the person making it, needing crossings', () => {
    expect(draftOf(undefined, { id: 'me' })).toMatchObject({ owner: 'me', mode: 'crossing_required', enabled: true, side_a: [] })
  })
  it('edits a barrier by its group ids', () => {
    expect(draftOf(barrier, { id: 'me' })).toMatchObject({ owner: 'q', mode: 'block', enabled: false, side_a: ['r'], side_b: ['t'] })
  })
  it('refuses a nameless barrier, an empty side and a group on both sides', () => {
    const d = draftOf(undefined, { id: 'me' })
    expect(draftProblems(d)).toEqual({ name: expect.any(String), side_a: expect.any(String), side_b: expect.any(String) })
    expect(draftProblems({ ...d, name: 'X', side_a: ['g'], side_b: ['g'] })).toEqual({ side_b: 'A group can be on one side only.' })
    expect(draftProblems({ ...d, name: 'X', side_a: ['g'], side_b: ['h'] })).toEqual({})
  })
})

describe('crossings and attempts', () => {
  it('says each crossing state in words', () => {
    expect(crossingBadge({ status: 'approved' })).toEqual({ tone: 'running', words: 'Crossing in force' })
    expect(crossingBadge({ status: 'expired' }).words).toBe('Ended')
  })
  it('allows 1 to 30 whole days', () => {
    expect(daysProblem('14')).toBeUndefined()
    expect(daysProblem('0')).toBeDefined()
    expect(daysProblem('31')).toBeDefined()
    expect(daysProblem('2.5')).toBeDefined()
  })
  it('says what a crossing opens', () => {
    const bob = { id: 'b', name: 'Bob Brown' }
    const pete = { id: 'p', name: 'Pete Park' }
    expect(crossingWords({ user: bob, counterpart: pete })).toBe('Bob Brown with Pete Park')
    expect(crossingWords({ user: bob, counterpart: pete, resource: { kind: 'site', id: 's', name: 'margins' } })).toBe('Bob Brown to Pete Park’s site margins')
    expect(crossingWords({ user: bob, counterpart: pete, resource: { kind: 'project', id: 'x', name: '' } })).toBe('Bob Brown to Pete Park’s project (gone)')
  })
  it('says what a barrier cuts off, and whom from', () => {
    expect(suspensionTitle({ kind: 'data_source', name: 'Prices', owners: ['Quinn Quist'] })).toBe('Data source Prices of Quinn Quist')
    expect(suspensionTitle({ kind: 'site', name: 'margins', owners: [] })).toBe('Hosted site margins')
    expect(suspensionTitle({ kind: 'igloo', name: 'curves', owners: ['Alice Adams'] })).toBe('Shared igloo curves of Alice Adams')
    expect(suspendedPeople(['A', 'B'])).toBe('A, B')
    expect(suspendedPeople(['A', 'B', 'C', 'D'], 2)).toBe('A, B and 2 more')
  })
  it('says who was stopped doing what', () => {
    const e = { actor: { id: 'e', name: 'Erin Evans' }, other: { id: 'p', name: 'Pete Park' }, purpose: 'inspect' } as BarrierEvent
    expect(attempt(e)).toBe('Erin Evans was stopped opening an igloo of Pete Park')
  })
})
