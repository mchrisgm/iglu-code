import { describe, expect, it } from 'vitest'
import { bellLabel, countText, severityTone } from './notificationView'

describe('bell', () => {
  it('names the unread count in its label', () => {
    expect(bellLabel(0)).toBe('Notifications')
    expect(bellLabel(1)).toBe('Notifications, 1 unread')
    expect(bellLabel(12)).toBe('Notifications, 12 unread')
  })

  it('shows at most two characters on the badge', () => {
    expect(countText(0)).toBe('')
    expect(countText(7)).toBe('7')
    expect(countText(10)).toBe('9+')
  })
})

describe('severityTone', () => {
  it('marks warnings and critical notices, not info', () => {
    expect(severityTone('info')).toBeUndefined()
    expect(severityTone('warning')).toEqual({ tone: 'info', word: 'Warning' })
    expect(severityTone('critical')).toEqual({ tone: 'danger', word: 'Critical' })
  })
})
