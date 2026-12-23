import { describe, expect, it } from 'vitest'
import { adjustedText, copyName, diskFor, sourcesOf, stopFor, type DuplicateChoices } from './duplicateView'

const choices = (over: Partial<DuplicateChoices> = {}): DuplicateChoices => ({
  level: 'approval',
  may: true,
  as_admin: false,
  settings: {},
  adjusted: [],
  runtimes: {},
  data: [],
  jobs: 0,
  needs_stop: false,
  disk_gb: 20,
  save_points: [
    { name: 'base', kind: 'base', note: '', disk_gb: 10, usable: true },
    { name: 'iglu-1', kind: 'save', note: 'before the upgrade', taken_at: '2026-12-18T10:00:00Z', disk_gb: 20, usable: true },
    { name: 'iglu-2', kind: 'auto', note: '', taken_at: '2026-12-19T10:00:00Z', disk_gb: 40, usable: false, why: 'drives' },
  ],
  ...over,
})

describe('copyName', () => {
  it('names the copy after the igloo, with a number when that is taken', () => {
    expect(copyName('risk-model', ['risk-model'])).toBe('risk-model-copy')
    expect(copyName('risk-model', ['risk-model', 'risk-model-copy'])).toBe('risk-model-copy-2')
  })

  it('does not pile up copies of copies', () => {
    expect(copyName('risk-model-copy', ['risk-model', 'risk-model-copy'])).toBe('risk-model-copy-2')
    expect(copyName('risk-model-copy-2', ['risk-model-copy', 'risk-model-copy-2'])).toBe('risk-model-copy-3')
  })
})

describe('sourcesOf', () => {
  it('offers the igloo as it is, then its save points, newest first', () => {
    const s = sourcesOf(choices())
    expect(s.map((o) => [o.value, o.usable])).toEqual([['', true], ['iglu-2', false], ['iglu-1', true], ['base', true]])
    expect(s[0].label).toBe('As it is now')
    expect(s[1].label).toContain('network drives were connected')
    expect(s[2].label).toContain('before the upgrade')
    const onZFS = choices({ save_points: [{ name: 'iglu-1', kind: 'save', note: '', disk_gb: 20, usable: false, why: 'storage' }] })
    expect(sourcesOf(onZFS)[1].label).toContain('this storage can’t copy')
  })
})

describe('diskFor', () => {
  it('is the disk of what is copied', () => {
    expect(diskFor(choices(), '')).toBe(20)
    expect(diskFor(choices(), 'base')).toBe(10)
  })
})

describe('stopFor', () => {
  it('asks only for a running igloo that is copied as it is', () => {
    expect(stopFor(choices(), 'running', '')).toBe('ask')
    expect(stopFor(choices(), 'stopped', '')).toBe('no')
    expect(stopFor(choices(), 'running', 'base')).toBe('no')
  })

  it('stops one with network drives', () => {
    expect(stopFor(choices({ needs_stop: true }), 'running', '')).toBe('must')
    expect(stopFor(choices({ needs_stop: true }), 'running', 'base')).toBe('no')
  })
})

describe('adjustedText', () => {
  const label = (key: string) => ({ 'igloos.cores': 'Processors', 'igloos.memory_mb': 'Memory' })[key]
  it('names what the policies changed', () => {
    expect(adjustedText(['igloos.cores'], label)).toBe('Processors is not as in the original, because of what your policies allow now.')
    expect(adjustedText(['igloos.cores', 'igloos.memory_mb'], label)).toBe('Processors and Memory are not as in the original, because of what your policies allow now.')
  })
  it('says nothing about settings the dialog does not show', () => {
    expect(adjustedText(['hidden.one'], label)).toBe('')
  })
})
