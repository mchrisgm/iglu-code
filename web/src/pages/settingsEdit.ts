import type { SettingDefinition, SettingValue } from '../api/client'

/** What a setting's control holds while it is being edited. */
export type Input = string | boolean | string[]
/** One change as `PATCH /api/admin/settings` takes it; with `ceiling`, to the setting's ceiling. */
export type Change = ({ key: string; value: unknown } | { key: string; reset: true }) & { ceiling?: true }
/** The changes not saved yet, by draftKey. */
export type Draft = Record<string, Change>

/** Where a change sits in the draft: a ceiling change apart from a value change to the same setting. */
export const draftKey = (change: Change) => (change.ceiling ? `${change.key}#ceiling` : change.key)

const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b)
const choices = (def: SettingDefinition) => def.type === 'list' && !!def.allowed?.length
// shortcut: objects are edited as JSON text here; part-by-part forms come with the policy editor (#88).
const asJSON = (def: SettingDefinition) => def.type === 'object' || def.elem === 'object'

/** A value as its control holds it: a switch, ticked choices, or text. */
export function toInput(def: SettingDefinition, value: unknown): Input {
  if (def.type === 'bool') return value === true
  if (asJSON(def)) return JSON.stringify(value ?? def.default)
  if (Array.isArray(value)) return choices(def) ? value.map(String) : value.join(', ')
  return value == null ? '' : String(value)
}

const range = (def: SettingDefinition, noun: string) =>
  def.min != null && def.max != null
    ? `${noun} from ${def.min} to ${def.max}`
    : def.min != null
      ? `${noun} of at least ${def.min}`
      : def.max != null
        ? `${noun} of at most ${def.max}`
        : noun

/**
 * What the control holds as the value to send, or what is wrong with it.
 * Only numbers are judged here; the server judges everything, and its words
 * are shown when it refuses.
 */
export function parse(def: SettingDefinition, input: Input): { value: unknown } | { problem: string } {
  if (typeof input !== 'string') return { value: input }
  const text = input.trim()
  if (asJSON(def)) {
    const example = def.type === 'object' ? '{"keep_daily": 7}' : '[{"id": "firm-data"}]'
    try {
      const value: unknown = JSON.parse(text)
      const fits = def.type === 'object' ? typeof value === 'object' && value !== null && !Array.isArray(value) : Array.isArray(value)
      if (fits) return { value }
    } catch {
      // falls through to the problem below
    }
    return { problem: `Enter the value as JSON, such as ${example}.` }
  }
  if (def.type === 'int' || def.type === 'number') {
    const n = Number(text)
    const fits = text !== '' && Number.isFinite(n) && (def.type === 'number' || Number.isInteger(n)) && (def.min == null || n >= def.min) && (def.max == null || n <= def.max)
    return fits ? { value: n } : { problem: `Enter ${range(def, def.type === 'int' ? 'a whole number' : 'a number')}.` }
  }
  if (def.type === 'list') return { value: text.split(',').map((item) => item.trim()).filter(Boolean) }
  return { value: text }
}

/** What a value must look like, said before the person types. */
export function hint(def: SettingDefinition): string {
  switch (def.type) {
    case 'int':
      return `${range(def, 'A whole number')}.`
    case 'number':
      return `${range(def, 'A number')}.`
    case 'duration':
      return 'A length of time such as 30m or 2h.'
    case 'object':
      return 'Write the value as JSON. The settings reference lists its parts.'
    case 'list':
      if (asJSON(def)) return 'Write the list as JSON. The settings reference lists the parts of each item.'
      return choices(def) ? '' : 'Separate items with commas. Leave empty for none.'
    case 'regex':
      return 'A regular expression.'
    case 'cidr':
      return 'A network in CIDR form, such as 10.0.0.0/8.'
    default:
      return ''
  }
}

/**
 * The draft with one more change. A change back to the value in force leaves
 * nothing to save; one to the default is a reset, so later defaults reach the
 * deployment; a reset of something already at its default is nothing.
 */
export function withChange(draft: Draft, def: SettingDefinition, current: SettingValue | undefined, change: Change): Draft {
  const { [change.key]: _, ...rest } = draft
  const reset = 'reset' in change || same(change.value, def.default)
  if (reset) return current?.changed ? { ...rest, [change.key]: { key: change.key, reset: true } } : rest
  return !def.sensitive && same(change.value, current?.value) ? rest : { ...rest, [change.key]: change }
}

/**
 * The draft with one more ceiling change. A ceiling equal to the one in force
 * leaves nothing to save, and so does removing a ceiling there is none of.
 */
export function withCeiling(draft: Draft, current: SettingValue | undefined, change: Change): Draft {
  const { [draftKey(change)]: _, ...rest } = draft
  const keep = 'reset' in change ? current?.ceiling != null : !same(change.value, current?.ceiling)
  return keep ? { ...rest, [draftKey(change)]: change } : rest
}

/** Changes kept in the tab across a sign-in, checked again: session storage is not ours alone. */
export function restored(kept: unknown, registry: SettingDefinition[]): Draft {
  const draft: Draft = {}
  if (!kept || typeof kept !== 'object') return draft
  for (const [at, change] of Object.entries(kept as Record<string, Partial<{ key: unknown; value: unknown; reset: unknown; ceiling: unknown }> | null>)) {
    if (!change || typeof change !== 'object' || typeof change.key !== 'string') continue
    const key = change.key
    const ceiling = change.ceiling === true ? ({ ceiling: true } as const) : {}
    const def = registry.find((d) => d.key === key)
    if (at !== draftKey({ key, reset: true, ...ceiling }) || !def || (ceiling.ceiling && !def.has_ceiling)) continue
    if (change.reset === true) draft[at] = { key, reset: true, ...ceiling }
    else if ('value' in change) draft[at] = { key, value: change.value, ...ceiling }
  }
  return draft
}
