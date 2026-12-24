import type { components } from '../api/schema'
import { jumpTime } from './liveLogs'
import { dateFormat } from '../time'

export type Freeze = components['schemas']['Freeze']
export type FreezeDraft = components['schemas']['FreezeDraft']
export type EmergencyStop = components['schemas']['EmergencyStop']
export type StopDraft = components['schemas']['EmergencyStopDraft']
export type CutIgloo = components['schemas']['CutIgloo']

const shortTime = dateFormat({ dateStyle: 'medium', timeStyle: 'short' }).format

/** The banner's sentence for a freeze in force (spec §15.1): the admin's message, the expected end, and who it holds back. */
export function freezeText(f: Freeze, format: (d: Date) => string = shortTime): string {
  const who =
    f.scope === 'all' ? 'New igloos can’t be created, started or resumed.' : f.scope === 'users' ? 'You can’t create, start or resume igloos.' : `Some ${f.scope} can’t create, start or resume igloos.`
  const until = f.eta ? ` Expected to end ${format(new Date(f.eta))}.` : ''
  return `${f.message}${until} ${who} Running igloos carry on.`
}

/** A new freeze as the admin typed it. Times are datetime-local values. */
export type FreezeForm = { scope: FreezeDraft['scope']; targets: string[]; message: string; eta: string; start: string; reason: string }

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

/** What each emergency stop mode does, for the form and the list (spec §15.1). */
export const stopModes: Record<StopDraft['mode'], { label: string; help: string }> = {
  save_and_stop: { label: 'Save and stop', help: 'Takes a save point, then shuts each igloo down. Ten at a time.' },
  hard_stop: { label: 'Stop at once', help: 'Stops each igloo immediately. No save point; unsaved work is lost.' },
  network_cut: { label: 'Cut the network', help: 'Blocks all traffic but Iglu’s own. Igloos keep running, for investigation.' },
}

/** A new emergency stop as the admin chose it; the tag is typed, the other targets picked. */
export type StopForm = { scope: StopDraft['scope']; targets: string[]; tag: string; mode: StopDraft['mode']; reason: string }

export const emptyStop: StopForm = { scope: 'all', targets: [], tag: '', mode: 'save_and_stop', reason: '' }

/** The request for a form, with the confirmation phrase once typed. */
export function stopRequest(f: StopForm, confirm?: string): StopDraft {
  const out: StopDraft = { scope: f.scope, mode: f.mode, reason: f.reason.trim() }
  if (f.scope === 'tag') out.targets = [f.tag.trim()]
  else if (f.scope !== 'all') out.targets = f.targets
  if (confirm !== undefined) out.confirm = confirm
  return out
}

/** A stop's progress in words: done, failed and remaining (spec §15.1). */
export function stopProgress(s: Pick<EmergencyStop, 'done' | 'failed' | 'skipped' | 'remaining'>): string {
  const parts = [`${s.done} done`]
  if (s.skipped) parts.push(`${s.skipped} had nothing to do`)
  if (s.failed) parts.push(`${s.failed} failed`)
  parts.push(`${s.remaining} remaining`)
  return parts.join(', ')
}

/** The igloos a restored stop leaves cut off, and what holds each (spec §15.1). */
export const stillCut = (igloos: CutIgloo[]): string => `Still cut off: ${igloos.map((i) => `${i.name} (${i.held_by === 'quarantine' ? 'quarantined' : 'another emergency stop'})`).join(', ')}.`
