import { describe, expect, it } from 'vitest'
import { pollEvery } from './iglooView'

describe('dashboard polling', () => {
  it('asks every 2 s while an igloo is changing or queued, otherwise every 30 s', () => {
    expect(pollEvery([{ status: 'starting' }])).toBe(2000)
    expect(pollEvery([{ status: 'saved', waiting: {} }])).toBe(2000)
    expect(pollEvery([{ status: 'running' }, { status: 'saved' }])).toBe(30_000)
    expect(pollEvery([])).toBe(30_000)
  })
})
