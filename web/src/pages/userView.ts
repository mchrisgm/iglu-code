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
