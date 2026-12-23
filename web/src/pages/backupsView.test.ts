import { describe, expect, it } from 'vitest'
import { coverageFacts, coverageText, drillAsker, drillText, missingFirst, noneListed, spanText, targetRows, type CoverageIgloo, type Drill } from './backupsView'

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
    const of = (igloos: CoverageIgloo[], unreachable_nodes: string[] = []) => noneListed({ igloos, unreachable_nodes })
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

describe('recovery targets', () => {
  const badges = (more: object) => targetRows({ rpo_hours: 24, rto_hours: 1, rpo_missed: false, rto_missed: false, ...more }).map((t) => [t.target, t.measured, t.badge])
  it('says what is measured against each target and whether it is met', () => {
    expect(badges({ backup_age_seconds: 30 * 3600, rpo_missed: true, restore_seconds: 240 })).toEqual([
      ['At most 24 hours of work lost', 'Longest without a new backup: 30 hours', 'Target missed'],
      ['Working again within 1 hour', 'Slowest restore in the last drill: 4 minutes', 'Target met'],
    ])
    expect(badges({}).map((b) => b[2])).toEqual(['Not measured', 'Not measured'])
  })
  it('says how long something took in a fitting unit', () => {
    expect([20, 60, 5340, 5400, 47 * 3600, 48 * 3600].map(spanText)).toEqual(['under a minute', '1 minute', '89 minutes', '2 hours', '47 hours', '2 days'])
  })
})

describe('restore drills', () => {
  const sample = (result: Drill['result']) => ({ igloo_name: 'a', backup_at: '2026-12-20T02:00:00Z', result, detail: '' })
  const drill = (more: Partial<Drill>): Drill => ({ id: 'd', at: '2026-12-21T02:00:00Z', scheduled: true, result: 'passed', detail: '', samples: [], ...more })
  it('says what a drill did', () => {
    expect(drillText(drill({ samples: [sample('passed'), sample('failed')], result: 'failed' }))).toBe('1 of 2 backups came back and could be read.')
    expect(drillText(drill({ samples: [sample('passed'), sample('running')], result: 'running' }))).toBe('1 backup restored and read so far.')
    expect(drillText(drill({ result: 'running' }))).toBe('It begins within a minute.')
    expect(drillText(drill({ result: 'failed', detail: 'No igloo has a backup to restore.' }))).toBe('No igloo has a backup to restore.')
  })
  it('says who asked for it', () => {
    expect([drill({}), drill({ scheduled: false, requested_by_name: 'Ana' }), drill({ scheduled: false })].map(drillAsker)).toEqual(['On schedule', 'Asked for by Ana', 'Asked for by an admin'])
  })
})
