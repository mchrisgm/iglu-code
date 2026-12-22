import type { components } from '../api/schema'
import type { SettingDefinition, SettingValue } from '../api/client'

/** One part of an object value, declared as a setting is (spec §5.3, §5.7). */
export type Part = components['schemas']['SettingPart'] & { default?: unknown; sensitive?: boolean }
/** What a setting's control holds while it is being edited: text, a switch, ticked choices, or an object's own controls. */
export type Input = string | boolean | string[] | Parts | Items | Entries
/** An object with fixed parts. A part left out is not set. */
export type Parts = { parts: Record<string, Input> }
/** A list of objects. */
export type Items = { items: Input[] }
/** An object with free names, such as versions by language. */
export type Entries = { entries: { name: string; input: Input }[] }
/** One change as `PATCH /api/admin/settings` takes it; with `ceiling`, to the setting's ceiling. */
export type Change = ({ key: string; value: unknown } | { key: string; reset: true }) & { ceiling?: true }
/** The changes not saved yet, by draftKey. */
export type Draft = Record<string, Change>

/** Where a change sits in the draft: a ceiling change apart from a value change to the same setting. */
export const draftKey = (change: Change) => (change.ceiling ? `${change.key}#ceiling` : change.key)

// An object says the same whatever order its parts come in.
const inOrder = (_: string, v: unknown) => (typeof v === 'object' && v !== null && !Array.isArray(v) ? Object.fromEntries(Object.entries(v).sort(([a], [b]) => (a < b ? -1 : 1))) : v)
const same = (a: unknown, b: unknown) => JSON.stringify(a, inOrder) === JSON.stringify(b, inOrder)
const choices = (def: Part) => def.type === 'list' && !!def.allowed?.length
const objectOf = (value: unknown) => (typeof value === 'object' && value !== null && !Array.isArray(value) ? (value as Record<string, unknown>) : {})

/** A value as its control holds it. With no value, the default, or a control still to be filled in. */
export function toInput(def: Part, value: unknown): Input {
  if (def.type === 'bool') return value === true
  if (def.type === 'object') {
    const given = objectOf(value ?? def.default)
    if (def.values) return { entries: Object.entries(given).map(([name, v]) => ({ name, input: toInput(def.values!, v) })) }
    const shown = (def.fields ?? []).filter((part) => part.required || part.key in given)
    return { parts: Object.fromEntries(shown.map((part) => [part.key, toInput(part, given[part.key])])) }
  }
  if (def.item) {
    const given = value ?? def.default
    return { items: (Array.isArray(given) ? given : []).map((v) => toInput(def.item!, v)) }
  }
  if (Array.isArray(value)) return choices(def) ? value.map(String) : value.join(', ')
  if (choices(def)) return []
  if (def.type === 'enum' && value == null) return def.allowed?.[0] ?? ''
  return value == null ? '' : String(value)
}

const range = (def: Part, noun: string) =>
  def.min != null && def.max != null
    ? `${noun} from ${def.min} to ${def.max}`
    : def.min != null
      ? `${noun} of at least ${def.min}`
      : def.max != null
        ? `${noun} of at most ${def.max}`
        : noun

/** Said of an object when one of its parts is wrong; the part says what. */
export const partProblem = 'Correct the parts marked below.'

/**
 * What the control holds as the value to send, or what is wrong with it.
 * Only numbers, and what must be filled in, are judged here; the server judges
 * everything, and its words are shown when it refuses.
 */
export function parse(def: Part, input: Input): { value: unknown } | { problem: string } {
  if (typeof input === 'boolean' || Array.isArray(input)) return { value: input }
  if (typeof input === 'object') return parseObject(def, input)
  const text = input.trim()
  if (def.type === 'int' || def.type === 'number') {
    const n = Number(text)
    const fits = text !== '' && Number.isFinite(n) && (def.type === 'number' || Number.isInteger(n)) && (def.min == null || n >= def.min) && (def.max == null || n <= def.max)
    return fits ? { value: n } : { problem: `Enter ${range(def, def.type === 'int' ? 'a whole number' : 'a number')}.` }
  }
  if (def.type === 'list') return { value: text.split(',').map((item) => item.trim()).filter(Boolean) }
  if (def.required && !text) return { problem: 'Fill this in.' }
  return { value: text }
}

function parseObject(def: Part, input: Parts | Items | Entries): { value: unknown } | { problem: string } {
  const read: [string, ReturnType<typeof parse>][] =
    'items' in input
      ? input.items.map((item, i) => [String(i), parse(def.item!, item)])
      : 'entries' in input
        ? input.entries.map((e) => [e.name.trim(), parse(def.values!, e.input)])
        : (def.fields ?? []).flatMap((part) => (part.key in input.parts ? [[part.key, parse(part, input.parts[part.key])]] : []))
  const names = read.map(([name]) => name)
  if (read.some(([, r]) => 'problem' in r) || ('entries' in input && (names.includes('') || new Set(names).size < names.length))) return { problem: partProblem }
  const values = read.map(([name, r]) => [name, 'value' in r ? r.value : undefined])
  return { value: 'items' in input ? values.map(([, v]) => v) : Object.fromEntries(values) }
}

/** What is wrong with a free name: missing, or used by an earlier entry. */
export function nameProblem(entries: Entries['entries'], at: number): string {
  const name = entries[at].name.trim()
  if (!name) return 'Fill this in.'
  return entries.slice(0, at).some((e) => e.name.trim() === name) ? 'This is listed twice.' : ''
}

/** What a value must look like, said before the person types. */
export function hint(def: Part): string {
  switch (def.type) {
    case 'int':
      return `${range(def, 'A whole number')}.`
    case 'number':
      return `${range(def, 'A number')}.`
    case 'duration':
      return 'A length of time such as 30m or 2h.'
    case 'list':
      return choices(def) ? '' : `Separate items with commas. Leave empty for ${def.empty_means_all ? 'all' : 'none'}.`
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

/** An approver rule of download approval in words: `role:security` is "Everyone with the role security". */
export function approverName(rule: string, groups: { id: string; name: string }[]): string {
  if (rule === 'group_owners') return 'The owners of the person’s groups'
  if (rule === 'line_manager') return 'The person’s line manager'
  const [kind, ...rest] = rule.split(':')
  const value = rest.join(':')
  if (kind === 'group') return `Everyone in ${groups.find((g) => g.id === value)?.name ?? `group ${value}`}`
  if (kind === 'role') return `Everyone with the role ${value.replaceAll('_', ' ')}`
  return value || rule
}
