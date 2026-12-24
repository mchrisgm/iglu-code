import { describe, expect, it } from 'vitest'
import { emptyFreeze, emptyStop, freezeRequest, freezeText, stillCut, stopProgress, stopRequest, type Freeze } from './operationsView'

const freeze: Freeze = { id: '1', scope: 'all', message: 'Upgrading Proxmox.', starts_at: '2030-01-01T10:00:00Z', in_force: true }

describe('freezeText', () => {
  it('says what is held back and when it should end', () => {
    expect(freezeText({ ...freeze, eta: '2030-01-01T18:00:00Z' }, () => '18:00')).toBe(
      'Upgrading Proxmox. Expected to end 18:00. New igloos can’t be created, started or resumed. Running igloos carry on.',
    )
    expect(freezeText({ ...freeze, scope: 'groups' })).toBe('Upgrading Proxmox. Some groups can’t create, start or resume igloos. Running igloos carry on.')
    expect(freezeText({ ...freeze, scope: 'users' })).toBe('Upgrading Proxmox. You can’t create, start or resume igloos. Running igloos carry on.')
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

describe('stopRequest', () => {
  it('sends the typed tag, picked targets or none, and the confirmation once typed', () => {
    expect(stopRequest({ ...emptyStop, targets: ['x'], reason: ' Breach ' })).toEqual({ scope: 'all', mode: 'save_and_stop', reason: 'Breach' })
    expect(stopRequest({ ...emptyStop, scope: 'tag', tag: ' iglu-gpu ', mode: 'network_cut', reason: 'r' }, 'iglu-gpu')).toEqual({
      scope: 'tag',
      targets: ['iglu-gpu'],
      mode: 'network_cut',
      reason: 'r',
      confirm: 'iglu-gpu',
    })
    expect(stopRequest({ ...emptyStop, scope: 'users', targets: ['u1'], reason: 'r' }).targets).toEqual(['u1'])
  })
})

describe('stopProgress', () => {
  it('names only the outcomes there are', () => {
    expect(stopProgress({ done: 3, failed: 0, skipped: 0, remaining: 9 })).toBe('3 done, 9 remaining')
    expect(stopProgress({ done: 10, failed: 1, skipped: 1, remaining: 0 })).toBe('10 done, 1 had nothing to do, 1 failed, 0 remaining')
  })
})

describe('stillCut', () => {
  it('names each igloo and what holds its network', () => {
    expect(
      stillCut([
        { id: 'a', name: 'lab', held_by: 'quarantine' },
        { id: 'b', name: 'web', held_by: 'stop' },
      ]),
    ).toBe('Still cut off: lab (quarantined), web (another emergency stop).')
  })
})
