import { describe, expect, it } from 'vitest'
import { emptyFreeze, freezeRequest, freezeText, type Freeze } from './operationsView'

const freeze: Freeze = { id: '1', scope: 'all', message: 'Upgrading Proxmox.', starts_at: '2030-01-01T10:00:00Z', in_force: true }

describe('freezeText', () => {
  it('says what is held back and when it should end', () => {
    expect(freezeText({ ...freeze, eta: '2030-01-01T18:00:00Z' }, () => '18:00')).toBe(
      'Upgrading Proxmox. Expected to end 18:00. New igloos can’t be created, started or resumed. Running igloos carry on.',
    )
    expect(freezeText({ ...freeze, scope: 'groups' })).toBe('Upgrading Proxmox. Some groups can’t create, start or resume igloos. Running igloos carry on.')
  })
})

describe('freezeRequest', () => {
  it('sends targets only for a scoped freeze and leaves empty times out', () => {
    expect(freezeRequest({ ...emptyFreeze, targets: ['x'], message: ' Upgrade ', reason: ' Patch ' })).toEqual({ scope: 'all', message: 'Upgrade', reason: 'Patch' })
    const got = freezeRequest({ ...emptyFreeze, scope: 'templates', targets: ['r'], message: 'm', reason: 'r', eta: '2030-01-01T18:00' })
    expect(got.targets).toEqual(['r'])
    expect(got.eta).toMatch(/^2030-01-01T/)
    expect(got.starts_at).toBeUndefined()
  })
})
