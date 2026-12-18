import type { components } from '../api/schema'

export type Notification = components['schemas']['Notification']
export type NotificationKind = components['schemas']['NotificationKind']

/** The bell's accessible name, with the unread count when there is one. */
export const bellLabel = (unread: number) => (unread > 0 ? `Notifications, ${unread} unread` : 'Notifications')

/** The badge text: nothing when all is read, and never more than two characters. */
export const countText = (unread: number) => (unread <= 0 ? '' : unread > 9 ? '9+' : String(unread))

/** How a notice's severity is marked; info needs no mark. */
export function severityTone(severity: Notification['severity']): { tone: 'info' | 'danger'; word: string } | undefined {
  if (severity === 'critical') return { tone: 'danger', word: 'Critical' }
  if (severity === 'warning') return { tone: 'info', word: 'Warning' }
  return undefined
}

/** Tells the bell the new unread count after the page changed it. */
export const unreadEvent = 'iglu:unread'
export const announceUnread = (unread: number) => window.dispatchEvent(new CustomEvent<number>(unreadEvent, { detail: unread }))
