import { afterEach, describe, expect, it } from 'vitest'
import { dateFormat, dayOf, dayText, endOfDay, fromWall, relativeText, setZone, wallTime } from './time'

describe('times', () => {
  afterEach(() => setZone(undefined))

  it('shows them in the display time zone, even from a formatter made before it was known', () => {
    const clock = dateFormat({ hour: '2-digit', minute: '2-digit', hourCycle: 'h23' }, 'en-GB')
    setZone('Asia/Tokyo')
    expect(clock('2026-01-10T00:30:00Z')).toBe('09:30')
    setZone('No/Where') // an unknown name counts as UTC
    expect(clock.format(new Date('2026-01-10T00:30:00Z'))).toBe('00:30')
  })

  it('says how far off a time within a week is', () => {
    const now = new Date('2026-01-10T12:00:00Z')
    expect(relativeText('2026-01-10T15:00:00Z', now, 'en')).toBe('in 3 hours')
    expect(relativeText('2026-01-09T12:00:00Z', now, 'en')).toBe('yesterday')
    expect(relativeText('2026-01-10T11:59:50Z', now, 'en')).toBe('now')
    expect(relativeText('2026-02-10T12:00:00Z', now, 'en')).toBeUndefined()
  })

  it('reads typed dates and times on the clock it shows them on', () => {
    setZone('America/New_York')
    expect(fromWall('2027-01-31T14:00')).toBe('2027-01-31T19:00:00.000Z')
    expect(endOfDay('2027-07-31')).toBe('2027-08-01T03:59:59.000Z')
    expect(dayOf(endOfDay('2027-07-31'))).toBe('2027-07-31')
    // The day the clocks go forward, before and after 02:00.
    expect(fromWall('2027-03-14T01:30')).toBe('2027-03-14T06:30:00.000Z')
    expect(fromWall('2027-03-14T03:30')).toBe('2027-03-14T07:30:00.000Z')
    setZone('Pacific/Auckland')
    expect(wallTime('2027-01-31T19:00:00Z')).toBe('2027-02-01T08:00:00')
    expect(wallTime(fromWall('2027-01-31T00:00')!)).toBe('2027-01-31T00:00:00')
    expect([fromWall(''), fromWall('soon'), endOfDay(''), dayOf(null)]).toEqual([undefined, undefined, undefined, ''])
  })

  it('says a calendar day as that day, whatever the zone', () => {
    setZone('Pacific/Honolulu')
    expect(dayText('2027-01-31')).toBe(new Date('2027-01-31T00:00:00Z').toLocaleDateString(undefined, { dateStyle: 'medium', timeZone: 'UTC' }))
  })
})
