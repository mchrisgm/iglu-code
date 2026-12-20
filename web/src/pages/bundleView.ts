import type { CABundle, CACertificate } from '../api/client'

/** A CA bundle as the form holds it. */
export type BundleDraft = { id: string; name: string; pem: string; notes: string }

export function draftOf(b: CABundle | undefined): BundleDraft {
  return b ? { id: b.id, name: b.name, pem: b.pem, notes: b.notes } : { id: '', name: '', pem: '', notes: '' }
}

/** What the API takes: the id is in the path, or added on create. */
export function bodyOf(d: BundleDraft) {
  return { name: d.name.trim(), pem: d.pem, notes: d.notes.trim() }
}

const soon = 30 * 24 * 60 * 60 * 1000

/** Whether a certificate has expired, ends within 30 days, or is fine. */
export function expiry(c: CACertificate, now = new Date()): 'expired' | 'soon' | 'ok' {
  const end = new Date(c.not_after).getTime()
  if (end <= now.getTime()) return 'expired'
  return end - now.getTime() <= soon ? 'soon' : 'ok'
}

/** A draft kept while the person signed in again, if it still has the form's shape. */
export function keptBundle(kept: unknown): BundleDraft | undefined {
  if (typeof kept !== 'object' || kept === null) return undefined
  const d = kept as Record<string, unknown>
  return [d.id, d.name, d.pem, d.notes].every((v) => typeof v === 'string') ? (d as BundleDraft) : undefined
}
