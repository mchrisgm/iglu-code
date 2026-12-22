import type { AuditEvent } from '../api/client'
import { fromWall } from '../time'

/** The filters the audit screen keeps in its address, so a search can be shared or reloaded. */
export const filterNames = ['action', 'actor_upn', 'target_type', 'target_id', 'outcome', 'from', 'to', 'q'] as const
export type AuditFilter = Partial<Record<(typeof filterNames)[number], string>>

const day = /^\d{4}-\d{2}-\d{2}$/

/** The filters read from the address; anything else there is ignored. */
export function filterFrom(params: URLSearchParams): AuditFilter {
  const f: AuditFilter = {}
  for (const name of filterNames) {
    const value = params.get(name)?.trim()
    if (!value || ((name === 'from' || name === 'to') && !day.test(value))) continue
    f[name] = value
  }
  return f
}

/** Midnight at the start of a day on the firm's clock, `after` days later. */
const midnight = (value: string, after = 0) => {
  const [y, m, d] = value.split('-').map(Number)
  return fromWall(new Date(Date.UTC(y, m - 1, d + after)).toISOString().slice(0, 19)) ?? ''
}

/** The request for a page of events or an export. Days are the firm's; the last day counts in full. */
export function auditPath(base: string, f: AuditFilter, extra: { before?: number; format?: 'csv' | 'json' } = {}): string {
  const params = new URLSearchParams()
  for (const name of filterNames) {
    const value = f[name]
    if (!value) continue
    params.set(name, name === 'from' ? midnight(value) : name === 'to' ? midnight(value, 1) : value)
  }
  if (extra.before) params.set('before', String(extra.before))
  if (extra.format) params.set('format', extra.format)
  return `${base}${params.size ? `?${params}` : ''}`
}

/** An event's details as name and text pairs, with nested values written as JSON. */
export function detailLines(details: AuditEvent['details']): [string, string][] {
  return Object.entries(details).map(([k, v]) => [k, typeof v === 'object' && v !== null ? JSON.stringify(v) : String(v)])
}

/** Refusals and failures stand out; the rest stay quiet. */
export const outcomeTone = (outcome: AuditEvent['outcome']) => (outcome === 'success' ? 'neutral' : 'danger')
