import type { PermissionCategory, Role } from '../api/client'

export type PermissionGroup = { category: string; rows: { name: string; description: string; source: string }[] }

const names = new Intl.ListFormat('en', { type: 'conjunction' })
const sentence = (text: string) => text.charAt(0).toUpperCase() + text.slice(1)

/** Everything a role gives, by catalogue category, with where each permission comes from. */
export function permissionGroups(categories: PermissionCategory[], role: Role): PermissionGroup[] {
  const left = new Map(role.effective.map((e) => [e.permission, e.from]))
  const row = (name: string, description: string) => {
    const from = left.get(name)!
    left.delete(name)
    return { name, description: sentence(description), source: from.includes(role.name) ? 'Own' : `Inherited from ${names.format(from)}` }
  }
  const groups = categories.map((c) => ({
    category: c.name,
    rows: c.permissions.filter((p) => left.has(p.name)).map((p) => row(p.name, p.description)),
  }))
  // A permission the catalogue no longer names is still held, so it is still shown.
  groups.push({ category: 'Other', rows: [...left.keys()].map((name) => row(name, '')) })
  return groups.filter((g) => g.rows.length > 0)
}

const plural = new Intl.PluralRules('en')

/** One line on how much a role gives, and how much of that comes from the roles it inherits from. */
export function summary(role: Role): string {
  const all = role.effective.length
  if (all === 0) return 'No permissions'
  const inherited = role.effective.filter((e) => !e.from.includes(role.name)).length
  const total = `${all} ${plural.select(all) === 'one' ? 'permission' : 'permissions'}`
  return inherited ? `${total}, ${inherited} inherited` : total
}
