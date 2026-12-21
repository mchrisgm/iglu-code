import { describe, expect, it } from 'vitest'
import { erasureText, periodText, purgeSummary } from './privacyView'

describe('privacy view', () => {
  it('says a period in words', () => {
    expect(periodText({ value: 2555, unit: 'days' })).toBe('2,555 days')
    expect(periodText({ value: 1, unit: 'days' })).toBe('1 day')
  })
  it('sums a purge report up, biggest first, without zeros', () => {
    expect(purgeSummary({ counts: { notifications: 3, platform_logs: 12, usage_hourly: 0 } })).toBe('12 platform logs, 3 notifications')
    expect(purgeSummary({ counts: {} })).toBe('Nothing was due')
  })
  it('says where an erasure stands', () => {
    expect(erasureText({ user_id: 'x', requested_at: '2026-12-21T10:00:00Z', igloos_left: 2 })).toMatch(/Deleting 2 igloos/)
    expect(erasureText({ user_id: 'x', requested_at: '2026-12-21T10:00:00Z', igloos_left: 0, finished_at: '2026-12-21T10:05:00Z' })).toMatch(/^Erased /)
  })
})
