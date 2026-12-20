import type { components } from '../api/schema'
import { jumpTime } from './liveLogs'

export type Freeze = components['schemas']['Freeze']
export type FreezeDraft = components['schemas']['FreezeDraft']

const shortTime = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' }).format

/** The banner's sentence for a freeze in force (spec §15.1): the admin's message, the expected end, and who it holds back. */
export function freezeText(f: Freeze, format: (d: Date) => string = shortTime): string {
  const who = f.scope === 'all' ? 'New igloos can’t be created, started or resumed.' : `Some ${f.scope} can’t create, start or resume igloos.`
  const until = f.eta ? ` Expected to end ${format(new Date(f.eta))}.` : ''
  return `${f.message}${until} ${who} Running igloos carry on.`
}

/** A new freeze as the admin typed it. Times are datetime-local values. */
export type FreezeForm = { scope: Freeze['scope']; targets: string[]; message: string; eta: string; start: string; reason: string }

export const emptyFreeze: FreezeForm = { scope: 'all', targets: [], message: '', eta: '', start: '', reason: '' }

/** The request for a form: targets only for a scoped freeze, empty times left for the server's defaults. */
export function freezeRequest(f: FreezeForm): FreezeDraft {
  const out: FreezeDraft = { scope: f.scope, message: f.message.trim(), reason: f.reason.trim() }
  if (f.scope !== 'all') out.targets = f.targets
  const eta = jumpTime(f.eta)
  const start = jumpTime(f.start)
  if (eta) out.eta = eta
  if (start) out.starts_at = start
  return out
}
