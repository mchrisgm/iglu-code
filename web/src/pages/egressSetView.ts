import type { EgressSet, NamedRef } from '../api/client'

/** An egress set as the form holds it: domains as typed text. */
export type EgressSetDraft = { id: string; name: string; description: string; domains: string; owner?: NamedRef; review_due: string }

/** The domains in what was typed: separated by commas, spaces or new lines. */
export const domainsFrom = (text: string) => text.split(/[\s,]+/).filter(Boolean)

/** An id made from a name: lower-case letters and digits joined by dashes. */
export const idFrom = (name: string) =>
  name
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '')
    .slice(0, 64)

const day = (d: Date) => d.toISOString().slice(0, 10)

/** The form for a set, or for a new one owned by `me` and due for review in a year. */
export function draftOf(set: EgressSet | undefined, me: NamedRef, today = new Date()): EgressSetDraft {
  if (set) return { id: set.id, name: set.name, description: set.description, domains: set.domains.join('\n'), owner: set.owner, review_due: set.review_due }
  const due = new Date(today)
  due.setUTCFullYear(due.getUTCFullYear() + 1)
  return { id: '', name: '', description: '', domains: '', owner: me, review_due: day(due) }
}

/** Whether a set's review is overdue, due within 30 days, or not yet. */
export function reviewState(due: string, today = new Date()): 'overdue' | 'soon' | 'ok' {
  const now = day(today)
  if (due < now) return 'overdue'
  const soon = new Date(today)
  soon.setUTCDate(soon.getUTCDate() + 30)
  return due <= day(soon) ? 'soon' : 'ok'
}

const text = (v: unknown): v is string => typeof v === 'string'

/** A draft kept while the person signed in again, if it still has the form's shape. */
export function keptSet(kept: unknown): EgressSetDraft | undefined {
  if (typeof kept !== 'object' || kept === null) return undefined
  const d = kept as Record<string, unknown>
  if (![d.id, d.name, d.description, d.domains, d.review_due].every(text)) return undefined
  const owner = d.owner as Record<string, unknown> | undefined
  if (owner !== undefined && !(typeof owner === 'object' && owner !== null && text(owner.id) && text(owner.name))) return undefined
  return d as EgressSetDraft
}
