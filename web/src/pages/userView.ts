import type { AdminUser } from '../api/client'

/** What Iglu knows about where a person works, on one line; empty when it knows nothing. */
export function about(user: AdminUser): string {
  const line = [user.job_title, user.department, user.cost_centre && `cost centre ${user.cost_centre}`].filter(Boolean).join(', ')
  return line.charAt(0).toUpperCase() + line.slice(1)
}

/** The request for the list of people, with the search and the status when they are set. */
export function usersPath(q: string, status: string): string {
  const params = new URLSearchParams()
  if (q.trim()) params.set('q', q.trim())
  if (status) params.set('status', status)
  return `/api/admin/users${params.size ? `?${params}` : ''}`
}

/** A suspended person's standing in words: who suspended them, or whom they were merged into. */
export function standing(user: AdminUser): string {
  if (user.status !== 'suspended') return ''
  if (user.suspended_by === 'merged') return `Merged into ${user.merged_into || 'someone else'}`
  if (user.suspended_by === 'directory') return 'Suspended by the SCIM directory'
  return user.suspended_by === 'provider' ? 'Suspended by a sign-in provider' : 'Suspended by a person'
}

/** What a merge did, including each igloo that took a new name. */
export function mergedNotice(from: string, into: string, renamed: { from: string; to: string }[]): string {
  const merged = `${from} is merged into ${into}.`
  if (renamed.length === 0) return merged
  const names = renamed.map((r) => `${r.from} is now ${r.to}`).join(', ')
  const what = renamed.length === 1 ? 'an igloo by the same name' : 'igloos by the same names'
  return `${merged} ${into} already had ${what}, so ${names}.`
}
