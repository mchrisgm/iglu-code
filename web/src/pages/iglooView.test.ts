import { describe, expect, it } from 'vitest'
import { actions, busy, lifetimeText, repoText, sizeText, statusLabel, statusTone } from './iglooView'

describe('status', () => {
  it('words every status and marks running warm, error red', () => {
    expect(statusLabel('running')).toBe('Running')
    expect(statusLabel('configuring')).toBe('Configuring')
    expect(statusTone('running')).toBe('running')
    expect(statusTone('error')).toBe('danger')
    expect(statusTone('stopped')).toBe('neutral')
    expect(statusTone('starting')).toBe('info')
  })

  it('treats the in-between statuses as busy, so the page keeps watching', () => {
    expect(busy('queued')).toBe(true)
    expect(busy('cloning')).toBe(true)
    expect(busy('running')).toBe(false)
    expect(busy('saved')).toBe(false)
  })

  it('offers start when stopped or saved and stop when running', () => {
    expect(actions('stopped')).toEqual({ start: true, stop: false, remove: true })
    expect(actions('saved')).toEqual({ start: true, stop: false, remove: true })
    expect(actions('running')).toEqual({ start: false, stop: true, remove: true })
    expect(actions('creating')).toEqual({ start: false, stop: false, remove: false })
    expect(actions('error')).toEqual({ start: false, stop: false, remove: true })
  })
})

describe('facts', () => {
  it('reads the size from the settings', () => {
    expect(sizeText({ 'igloos.cores': 2, 'igloos.memory_mb': 4096, 'igloos.disk_gb': 20 })).toBe('2 cores · 4 GB memory · 20 GB disk')
    expect(sizeText({ 'igloos.cores': 1, 'igloos.memory_mb': 1536, 'igloos.disk_gb': 8 })).toBe('1 core · 1.5 GB memory · 8 GB disk')
    expect(sizeText({})).toBe('')
  })

  it('names the repositories, or a blank workspace', () => {
    expect(repoText([])).toBe('Blank workspace')
    expect(repoText([{ provider: 'github', repo: 'firm/app', branch: 'main' }])).toBe('firm/app (main)')
    expect(repoText([{ provider: 'github', repo: 'firm/app' }, { provider: 'azure_devops', repo: 'firm/Risk/model' }])).toBe('firm/app and 1 more')
  })

  it('says how long is left of the lifetime', () => {
    const made = '2026-12-01T10:00:00Z'
    expect(lifetimeText(made, { 'igloos.max_lifetime_days': 30 }, new Date('2026-12-18T10:00:00Z'))).toBe('Ends in 13 days')
    expect(lifetimeText(made, { 'igloos.max_lifetime_days': 30 }, new Date('2026-12-30T22:00:00Z'))).toBe('Ends in 12 hours')
    expect(lifetimeText(made, { 'igloos.max_lifetime_days': 30 }, new Date('2027-01-02T10:00:00Z'))).toBe('Lifetime over')
    expect(lifetimeText(made, { 'igloos.max_lifetime_days': 0 }, new Date())).toBe('No time limit')
    expect(lifetimeText(made, {}, new Date())).toBe('No time limit')
  })
})
