import type { PersonalSecret } from '../api/client'
import { dayOf, endOfDay } from '../time'

/** The secret as the form edits it. The value is never loaded, only typed. */
export type SecretDraft = {
  name: string
  value: string
  description: string
  delivery: PersonalSecret['delivery']
  /** All the person's igloos, rather than the chosen ones. */
  everywhere: boolean
  igloos: string[]
  /** A day as YYYY-MM-DD, or empty for none. */
  expires: string
}

export function draftOf(s: PersonalSecret | undefined): SecretDraft {
  return {
    name: s?.name ?? '',
    value: '',
    description: s?.description ?? '',
    delivery: s?.delivery ?? 'env',
    everywhere: !s?.igloo_ids,
    igloos: s?.igloo_ids ?? [],
    expires: dayOf(s?.expires_at),
  }
}

/** The request body. A value goes only when one was typed: when changing, that rotates the secret. */
export function bodyOf(d: SecretDraft) {
  return {
    name: d.name.trim().toUpperCase(),
    ...(d.value ? { value: d.value } : {}),
    description: d.description.trim(),
    delivery: d.delivery,
    igloo_ids: d.everywhere ? null : d.igloos,
    // A secret lasts through the day it expires on.
    expires_at: endOfDay(d.expires) ?? null,
  }
}

/** What is wrong with a name, before the server says so. Lower case is sent in capitals. */
export function nameProblem(name: string): string | undefined {
  const n = name.trim().toUpperCase()
  if (n.length < 2 || n.length > 64) return 'Use 2 to 64 characters, such as MY_API_KEY.'
  if (!/^[A-Z]/.test(n)) return 'Use a name starting with a letter, such as MY_API_KEY.'
  if (!/^[A-Z][A-Z0-9_]+$/.test(n)) return 'Use only letters, digits and underscores, such as MY_API_KEY.'
  return undefined
}

/** Reminders go out 7 days and 1 day before (spec §12.10); the list flags the same window. */
export function expiry(s: PersonalSecret, now = new Date()): 'expired' | 'soon' | 'ok' {
  if (!s.expires_at) return 'ok'
  const left = new Date(s.expires_at).getTime() - now.getTime()
  return left <= 0 ? 'expired' : left <= 7 * 24 * 3600 * 1000 ? 'soon' : 'ok'
}

export function scopeText(s: PersonalSecret, igloos: { id: string; name: string }[]): string {
  if (!s.igloo_ids) return 'All your igloos'
  const names = igloos.filter((i) => s.igloo_ids?.includes(i.id)).map((i) => i.name)
  return names.length ? names.join(', ') : 'No igloos you still have'
}

/** Where a file-delivered secret is, in each kind of igloo the person has. */
export function filePath(name: string, igloos: { workspace_kind: string }[]): string {
  const windows = igloos.filter((i) => i.workspace_kind === 'vm_windows').length
  const linux = `/run/iglu/personal/${name}`
  const onWindows = `C:\\ProgramData\\Iglu\\run\\personal\\${name}`
  return windows === 0 ? linux : windows === igloos.length ? onWindows : `${linux}, or ${onWindows} in a Windows igloo`
}

export const deliveryText = (s: Pick<PersonalSecret, 'name' | 'delivery'>, igloos: { workspace_kind: string }[]) =>
  s.delivery === 'file' ? `File at ${filePath(s.name, igloos)}` : `Environment variable $${s.name}`
