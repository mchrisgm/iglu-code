import { describe, expect, it } from 'vitest'
import { checkName, serverRole, workerName } from './systemView'

describe('system status names', () => {
  it('names known checks and workers in words, and shows others as they are', () => {
    expect(checkName('entra')).toBe('Microsoft sign-in keys')
    expect(workerName('reconciler')).toBe('Igloo reconcile loop')
    expect(checkName('egress')).toBe('egress')
  })

  it('shows a server that went silent as a problem', () => {
    expect(serverRole.lost).toEqual({ tone: 'danger', label: 'Silent' })
  })
})
