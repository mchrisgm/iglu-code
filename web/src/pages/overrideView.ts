import type { SettingDefinition } from '../api/client'

/** An override as the editor holds it until it is saved: the end is a local date, or '' for none. */
export type OverrideDraft = { user: string; reason: string; ends: string; fields: Record<string, unknown> }

const pad = (n: number) => String(n).padStart(2, '0')

/** The local calendar day of a moment, as a date field holds it. */
export function dayOf(iso?: string | null): string {
  if (!iso) return ''
  const d = new Date(iso)
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`
}

/** The last moment of a local calendar day: an override that ends on a day counts all that day. */
export function endOfDay(day: string): string {
  const [y, m, d] = day.split('-').map(Number)
  return new Date(y, m - 1, d, 23, 59, 59).toISOString()
}

/** The body of PUT /api/admin/overrides/{user}. */
export function overrideBody(draft: OverrideDraft, version: number) {
  return { version, reason: draft.reason, fields: draft.fields, ...(draft.ends && { expires_at: endOfDay(draft.ends) }) }
}

const isRecord = (v: unknown): v is Record<string, unknown> => typeof v === 'object' && v !== null && !Array.isArray(v)

/** A draft kept in the tab across a sign-in, checked again: session storage is not ours alone. */
export function keptOverride(kept: unknown, defs: SettingDefinition[]): OverrideDraft | undefined {
  if (!isRecord(kept) || typeof kept.user !== 'string' || typeof kept.reason !== 'string' || typeof kept.ends !== 'string' || !isRecord(kept.fields)) return undefined
  if (kept.ends && !/^\d{4}-\d{2}-\d{2}$/.test(kept.ends)) return undefined
  const fields = Object.fromEntries(Object.entries(kept.fields).filter(([key]) => defs.some((d) => d.key === key)))
  return { user: kept.user, reason: kept.reason, ends: kept.ends, fields }
}
