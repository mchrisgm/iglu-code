import { describe, expect, it } from 'vitest'
import { checkName, workerName } from './systemView'

describe('system status names', () => {
  it('names known checks and workers in words, and shows others as they are', () => {
    expect(checkName('entra')).toBe('Microsoft sign-in keys')
    expect(workerName('reconciler')).toBe('Igloo reconcile loop')
    expect(checkName('egress')).toBe('egress')
  })
})
