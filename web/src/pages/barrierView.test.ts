import { describe, expect, it } from 'vitest'
import type { Barrier, BarrierEvent } from '../api/client'
import { attempt, crossingBadge, daysProblem, draftOf, draftProblems } from './barrierView'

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
  it('says who was stopped doing what', () => {
    const e = { actor: { id: 'e', name: 'Erin Evans' }, other: { id: 'p', name: 'Pete Park' }, purpose: 'inspect' } as BarrierEvent
    expect(attempt(e)).toBe('Erin Evans was stopped opening an igloo of Pete Park')
  })
})
