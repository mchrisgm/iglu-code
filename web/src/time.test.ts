import { afterEach, describe, expect, it } from 'vitest'
import { dateFormat, relativeText, setZone } from './time'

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
})
