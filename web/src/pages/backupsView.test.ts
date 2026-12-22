import { describe, expect, it } from 'vitest'
import { coverageFacts, coverageText, missingFirst, noneListed, type CoverageIgloo } from './backupsView'

const igloo = (name: string, missing: boolean, more: Partial<CoverageIgloo> = {}): CoverageIgloo => ({
  igloo_id: name, name, owner_name: 'Ana', schedule: 'daily', backups: 0, size_bytes: 0, missing, ...more,
})

describe('backup coverage', () => {
  it('counts and lists first the igloos with no recent backup', () => {
    const all = [igloo('a', false), igloo('b', true)]
    expect(coverageText(all)).toBe('1 of 2 has no backup from the last 48 hours.')
    expect(missingFirst(all).map((i) => i.name)).toEqual(['b', 'a'])
    expect(coverageText([all[0]])).toBe('All 1 have a backup from the last 48 hours.')
  })
  it('says when no backup at all is listed, which a missing permission looks like', () => {
    const of = (igloos: CoverageIgloo[], unreachable_nodes: string[] = []) => noneListed({ storage: 'pbs', total_bytes: 0, igloos, unreachable_nodes })
    expect(of([igloo('a', true), igloo('b', true, { schedule: 'off' })])).toBe(true)
    expect(of([igloo('a', true), igloo('b', false, { backups: 1 })])).toBe(false)
    expect(of([igloo('a', true)], ['pve2'])).toBe(false)
    expect(of([igloo('a', true, { schedule: 'off' })])).toBe(false)
  })
  it('says what is known of an igloo’s backups', () => {
    const when = () => 'today'
    expect(coverageFacts(igloo('a', false, { newest_at: 'x', backups: 2, size_bytes: 2 ** 31, verification: 'ok' }), when)).toEqual(['Newest today', '2 kept, 2 GB', 'Backed up daily', 'Verified'])
    expect(coverageFacts(igloo('b', true, { schedule: 'off' }), when)).toEqual(['No backup', '0 kept, 0 GB', 'Backups off in policy'])
  })
})
