import { describe, expect, it } from 'vitest'
import { pollEvery } from './iglooView'

describe('dashboard polling', () => {
  it('asks every 2 s while an igloo is changing or queued, otherwise every 30 s', () => {
    expect(pollEvery([{ status: 'starting' }])).toBe(2000)
    expect(pollEvery([{ status: 'saved', waiting: {} }])).toBe(2000)
    expect(pollEvery([{ status: 'running' }, { status: 'saved' }])).toBe(30_000)
    expect(pollEvery([])).toBe(30_000)
  })

  it('asks every 2 s while a running igloo is still being set up from its repository', () => {
    expect(pollEvery([{ status: 'running', setup: { state: 'running', step: 1, steps: 2 } }])).toBe(2000)
    expect(pollEvery([{ status: 'running', setup: { state: 'failed', step: 1, steps: 2 } }])).toBe(30_000)
    // Stopped before its steps ran: nothing changes until somebody starts it.
    expect(pollEvery([{ status: 'stopped', setup: { state: 'pending', step: 1, steps: 2 } }])).toBe(30_000)
  })
})
