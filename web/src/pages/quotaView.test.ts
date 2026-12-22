import { describe, expect, it } from 'vitest'
import { fill, idleText, limits, limitsSummary, nearlyFull, parseLimit, teamLine, useText } from './quotaView'

describe('quota words', () => {
  it('says how much of a limit is used, or that there is none', () => {
    expect(useText(48, 64, 'cores')).toBe('48 of 64 cores')
    expect(useText(12.5, null, 'GB')).toBe('12.5 GB, no limit')
    expect(useText(undefined, 5, 'sites')).toBe('Limit 5 sites')
    expect(useText(undefined, undefined, 'sites')).toBe('No limit')
  })
  it('fills a bar up to full, and a zero limit is full once used', () => {
    expect(fill(32, 64)).toBe(0.5)
    expect(fill(80, 64)).toBe(1)
    expect(fill(1, 0)).toBe(1)
    expect(fill(0, 0)).toBe(0)
    expect(nearlyFull(58, 64)).toBe(true)
    expect(nearlyFull(57, 64)).toBe(false)
  })
  it('reads a typed limit: empty is none, a whole number up to a million is one', () => {
    expect(parseLimit(' ')).toBeNull()
    expect(parseLimit('64')).toBe(64)
    expect(parseLimit('0')).toBe(0)
    expect(parseLimit('-1')).toBeUndefined()
    expect(parseLimit('2.5')).toBeUndefined()
    expect(parseLimit('1000001')).toBeUndefined()
  })
  it('counts hosted sites, and not yet team templates', () => {
    const usage = { running_cores: 1, running_memory_gb: 2, running_igloos: 1, total_disk_gb: 40, gpus: 0, sites: 3 }
    expect(limits.find((l) => l.key === 'sites')?.used?.(usage)).toBe(3)
    expect(limits.find((l) => l.key === 'team_templates')?.used).toBeUndefined()
  })
  it('says how long an igloo has been idle', () => {
    expect(idleText(2)).toBe('In use')
    expect(idleText(12)).toBe('Idle 12 min')
    expect(idleText(185)).toBe('Idle 3 h 5 min')
    expect(idleText(120)).toBe('Idle 2 h')
  })
  it('writes the dialog line and the settings summary', () => {
    expect(teamLine({ group: { name: 'Quant Developers' }, cores_used: 48, cores_limit: 64 })).toBe('Team: 48 of 64 cores in use · Quant Developers')
    expect(limitsSummary({ running_cores: 64, running_memory_gb: 256, total_disk_gb: 2000 })).toBe('64 cores · 256 GB memory · 2,000 GB disk')
    expect(limitsSummary({})).toBe('No limits')
  })
})
