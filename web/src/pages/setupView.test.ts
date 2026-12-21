import { describe, expect, it } from 'vitest'
import { nextStep, openOnce, setupWords, type SetupState } from './setupView'

const state = (over: Partial<SetupState> = {}): SetupState => ({
  done: 1,
  total: 8,
  finished: false,
  started: false,
  steps: [
    { id: 'identity', title: 'A', state: 'done', automatic: true, detail: '' },
    { id: 'proxmox', title: 'B', state: 'skipped', automatic: false, detail: '' },
    { id: 'storage', title: 'C', state: 'todo', automatic: false, detail: '' },
  ],
  ...over,
})

describe('setup wizard', () => {
  it('counts what is done', () => expect(setupWords(state())).toBe('Setup: 1 of 8 done'))

  it('works on the next step to do, then the skipped ones', () => {
    expect(nextStep(state())?.id).toBe('storage')
    const s = state()
    s.steps[2].state = 'done'
    expect(nextStep(s)?.id).toBe('proxmox')
  })

  it('opens itself once, only on a fresh install', () => {
    const store = new Map<string, string>()
    const storage = { getItem: (k: string) => store.get(k) ?? null, setItem: (k: string, v: string) => void store.set(k, v) }
    expect(openOnce(state({ started: true }), storage)).toBe(false)
    expect(openOnce(state(), storage)).toBe(true)
    expect(openOnce(state(), storage)).toBe(false)
  })
})
