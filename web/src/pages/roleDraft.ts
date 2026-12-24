import type { Role, RoleImpact } from '../api/client'

const list = new Intl.ListFormat('en', { type: 'conjunction' })
const plural = new Intl.PluralRules('en')
const count = (n: number, one: string, other: string) => `${n} ${plural.select(n) === 'one' ? one : other}`

/** What the chosen parents give: each permission with the names of the roles that hold it as their own. */
export function inherited(roles: Role[], parents: string[]): Map<string, string[]> {
  const from = new Map<string, Set<string>>()
  for (const role of roles.filter((r) => parents.includes(r.id))) {
    for (const e of role.effective) from.set(e.permission, new Set([...(from.get(e.permission) ?? []), ...e.from]))
  }
  return new Map([...from].map(([permission, names]) => [permission, [...names].sort()]))
}

/** The roles the one being edited cannot inherit from: itself and every role that inherits from it. */
export function cannotInherit(roles: Role[], id: string | undefined): Set<string> {
  const out = new Set<string>()
  if (!id) return out
  out.add(id)
  // Chains are at most 6 deep, so a few passes settle it.
  for (let grew = true; grew; ) {
    grew = false
    for (const role of roles) {
      if (!out.has(role.id) && role.parents.some((p) => out.has(p.id))) {
        out.add(role.id)
        grew = true
      }
    }
  }
  return out
}

export type Graph = {
  /** The role being edited is at level 0; an ancestor sits above everything that inherits from it. */
  nodes: { id: string; name: string; level: number; column: number }[]
  /** From a role to one it inherits from, by id. */
  edges: { from: string; to: string }[]
  columns: number
  levels: number
  /** The graph in words, for people who cannot see it. */
  label: string
}

/** Lays out the role being edited and everything it would inherit from. */
export function graph(roles: Role[], name: string, parents: string[]): Graph {
  const byId = new Map(roles.map((r) => [r.id, r]))
  const self = { id: '', name: name || 'This role' }
  const level = new Map<string, number>([[self.id, 0]])
  const edges: Graph['edges'] = []
  const walk = (from: string, to: string[], depth: number) => {
    for (const id of to) {
      const role = byId.get(id)
      if (!role || depth > 8) continue // an unknown parent, or a cycle the server will refuse
      if (!edges.some((e) => e.from === from && e.to === id)) edges.push({ from, to: id })
      level.set(id, Math.max(level.get(id) ?? 0, depth))
      walk(id, role.parents.map((p) => p.id), depth + 1)
    }
  }
  walk(self.id, parents, 1)

  const nodes = [...level]
    .map(([id, at]) => ({ id, name: id === self.id ? self.name : byId.get(id)!.name, level: at, column: 0 }))
    .sort((a, b) => a.level - b.level || a.name.localeCompare(b.name))
  const filled = new Map<number, number>()
  for (const node of nodes) {
    node.column = filled.get(node.level) ?? 0
    filled.set(node.level, node.column + 1)
  }

  const names = (ids: string[]) => list.format(ids.map((id) => byId.get(id)!.name).sort())
  const direct = parents.filter((id) => byId.has(id))
  const through = [...level.keys()].filter((id) => id !== self.id && !direct.includes(id))
  const label =
    direct.length === 0
      ? `${self.name} inherits from no other role.`
      : `${self.name} inherits from ${names(direct)}${through.length ? `, and through ${direct.length === 1 ? 'it' : 'them'} from ${names(through)}` : ''}.`
  return { nodes, edges, columns: Math.max(...filled.values()), levels: filled.size, label }
}

/** The impact preview's sentence (spec §4.1). "Up to", because some holders may have a permission from another role. */
export function impactSentence({ people, gained, lost }: RoleImpact): string {
  if (people === 0) return 'Nobody holds this role yet, so saving changes nobody’s permissions.'
  const who = count(people, 'person', 'people')
  if (gained.length === 0 && lost.length === 0) return `Saving changes no permissions for the ${who} who hold this role.`
  if (gained.length === 0) return `Saving removes ${count(lost.length, 'permission', 'permissions')} from ${who}.`
  const gives = `Saving gives ${people > 1 ? 'up to ' : ''}${who} ${count(gained.length, 'new permission', 'new permissions')}`
  return lost.length ? `${gives} and removes ${lost.length}.` : `${gives}.`
}

type Store = Pick<Storage, 'getItem' | 'setItem' | 'removeItem'>
const key = 'iglu.step-up'

type Kept = { path: string; draft: unknown; version?: number; at: number; returned?: boolean }
/** How long the way back stays open: about the time a sign-in takes, with room. */
const open = 10 * 60_000

function kept(storage: Store, now: number): Kept | undefined {
  try {
    const value = JSON.parse(storage.getItem(key) ?? 'null') as Partial<Kept> | null
    // Only a path inside Iglu: "//host" and "/\host" would leave it.
    if (typeof value?.path === 'string' && /^\/(?![/\\])/.test(value.path) && typeof value.at === 'number' && now - value.at <= open) return value as Kept
  } catch {
    // Not ours, or damaged: there is nothing to come back to.
  }
  return undefined
}

/**
 * Signing in again for a change (step-up) leaves the page and lands on the
 * dashboard. What was being done is kept in the tab's session storage so the
 * person is brought back to it with their work.
 */
export const stepUp = {
  /** `version` is of what the draft was made from, for useKept. */
  remember: (storage: Store, path: string, draft: unknown, now = Date.now(), version?: number) => storage.setItem(key, JSON.stringify({ path, draft, version, at: now })),
  /** The work kept for the page at `path`, once. */
  take: (storage: Store, path: string, now = Date.now()): unknown => stepUp.takeWork(storage, path, now).draft,
  takeWork: (storage: Store, path: string, now = Date.now()): Partial<Pick<Kept, 'draft' | 'version'>> => {
    const value = kept(storage, now)
    storage.removeItem(key)
    return value?.path === path ? value : {}
  },
}

/** The version to save against: of the work kept, until the page shows a newer one than it did when that came back. */
export const savedAgainst = (work: { kept?: unknown; from?: number; shown?: number }, version?: number) =>
  work.kept !== undefined && version === work.shown ? (work.from ?? version) : version

/** Where to go back to after signing in again, once. */
export function returnPath(storage: Store, now = Date.now()): string | undefined {
  const value = kept(storage, now)
  if (!value || value.returned) return undefined
  storage.setItem(key, JSON.stringify({ ...value, returned: true }))
  return value.path
}

type RoleChoices = { name: string; description: string; parents: string[]; permissions: string[] }

/** Whether the editor holds something the saved role does not; the order of ticking does not count. */
export const changedDraft = (saved: RoleChoices, now: RoleChoices) => {
  const flat = (d: RoleChoices) => JSON.stringify([d.name, d.description, [...d.parents].sort(), [...d.permissions].sort()])
  return flat(saved) !== flat(now)
}
