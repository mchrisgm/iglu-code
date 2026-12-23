import type { components } from '../api/schema'
import { dateFormat } from '../time'
import { savePointKind, savePointRows, type IglooStatus } from './iglooView'
import { suggestName } from './newIglooView'

export type DuplicateChoices = components['schemas']['DuplicateChoices']

const when = dateFormat({ dateStyle: 'medium', timeStyle: 'short' }).format

/** A name for the copy of an igloo: a copy's own copy counts on, instead of ending in -copy-copy. */
export const copyName = (name: string, taken: string[]) => suggestName(`${name.replace(/-copy(-\d+)?$/, '')}-copy`, taken)

const whyNot = {
  drives: 'network drives were connected, so it can’t be copied',
  storage: 'this storage can’t copy a virtual machine’s save points',
}

export type CopySource = { value: string; label: string; usable: boolean }

/** What an igloo can be copied from: its disk now, then its save points, newest first (spec §25.1). */
export const sourcesOf = (c: DuplicateChoices): CopySource[] => [
  { value: '', label: 'As it is now', usable: true },
  ...savePointRows(c.save_points).map((p) => ({
    value: p.name,
    label: [p.note || savePointKind(p.kind), p.taken_at && when(new Date(p.taken_at)), p.why && whyNot[p.why]].filter(Boolean).join(' · '),
    usable: p.usable,
  })),
]

/** The smallest disk, in GB, that holds what is copied. */
export const diskFor = (c: DuplicateChoices, source: string) => c.save_points.find((p) => p.name === source)?.disk_gb ?? c.disk_gb

/** Whether the igloo stops while its disk is copied: never, by choice, or because its network drives ask for it. */
export const stopFor = (c: DuplicateChoices, status: IglooStatus, source: string): 'no' | 'ask' | 'must' =>
  status !== 'running' || source !== '' ? 'no' : c.needs_stop ? 'must' : 'ask'

/** Which settings the copy does not get as they were, by the names the dialog shows. */
export function adjustedText(keys: string[], label: (key: string) => string | undefined): string {
  const names = keys.map(label).filter((l) => l !== undefined)
  if (names.length === 0) return ''
  const list = new Intl.ListFormat('en', { type: 'conjunction' }).format(names)
  return `${list} ${names.length === 1 ? 'is' : 'are'} not as in the original, because of what your policies allow now.`
}
