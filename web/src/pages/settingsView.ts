import type { Me, SettingCategory, SettingDefinition, SettingValue } from '../api/client'
import { adminSections, opens } from './adminNav'

/** What narrows the list: a category, or a search across all of them, and the two filters (spec §5.7). */
export type Filter = { category: string; q: string; changed?: boolean; fourEyes?: boolean }

/** A setting's value in words a person reads, never raw JSON. */
export function showValue(def: SettingDefinition, value: unknown): string {
  if (def.sensitive) return 'Hidden'
  if (typeof value === 'boolean') return value ? 'On' : 'Off'
  if (Array.isArray(value)) return value.length ? value.map((item) => (isObject(item) ? parts(item) : item)).join(value.some(isObject) ? '; ' : ', ') : 'None'
  if (isObject(value)) return Object.keys(value).length ? parts(value) : 'None'
  if (value === '' || value == null) return 'Not set'
  return def.unit ? `${value} ${def.unit}` : String(value)
}

const isObject = (v: unknown): v is Record<string, unknown> => typeof v === 'object' && v !== null && !Array.isArray(v)
const parts = (o: Record<string, unknown>): string =>
  Object.entries(o)
    .map(([key, v]) => `${key.replaceAll('_', ' ')} ${Array.isArray(v) ? v.join(', ') || 'none' : isObject(v) ? `(${parts(v)})` : String(v)}`)
    .join(', ')

/** The settings to list, in the registry's order. A search looks in every category. */
export function found(registry: SettingDefinition[], values: SettingValue[], categories: SettingCategory[], filter: Filter): SettingDefinition[] {
  const q = filter.q.trim().toLowerCase()
  const changed = new Set(values.filter((v) => v.changed).map((v) => v.key))
  const categoryName = (id: string) => categories.find((c) => c.id === id)?.name ?? ''
  return registry.filter(
    (d) =>
      d.scopes.includes('global') &&
      (q ? [d.label, d.key, d.help, categoryName(d.category)].some((text) => text.toLowerCase().includes(q)) : d.category === filter.category) &&
      (!filter.changed || changed.has(d.key)) &&
      (!filter.fourEyes || d.four_eyes),
  )
}

/** The category Settings opens on: the first with something in it, while most are still empty. */
export function settingsHome(categories: SettingCategory[], registry: SettingDefinition[]): string {
  return (categories.find((c) => registry.some((d) => d.category === c.id)) ?? categories[0])?.id ?? ''
}

const scopeName: Record<string, string> = { policy: 'Set per group', user_override: 'Set per person', igloo: 'Set per igloo' }

/** Where else a setting can be given a value, beyond the one for everyone that this screen shows. */
export const otherScopes = (def: SettingDefinition): string[] => def.scopes.flatMap((scope) => scopeName[scope] ?? [])

// The catalogues the spec files under a settings category (§10.1, §12.21, §13.5); their pages are Admin entries.
const catalogues: Record<string, string[]> = {
  projects_repositories: ['Naming rules', 'Repository locations', 'Branch protection', 'Repository templates'],
  languages_tools_quality: ['Code quality'],
  integrations: ['Integrations'],
}

/** The catalogue pages to link from a settings category, for someone who may read them. */
export const catalogueLinks = (category: string, me: Me) => adminSections.filter((s) => catalogues[category]?.includes(s.name) && opens(me, s))

/** Whether a path stays on Admin → Settings, where changes waiting to be saved are kept. */
export const onSettings = (path: string) => /^\/admin\/settings(\/[^/]+)?\/?$/.test(path)
