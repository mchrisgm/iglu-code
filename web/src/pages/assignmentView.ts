import type { AdminRole, AssignmentScope, PermissionCategory, Role, RoleAssignment } from '../api/client'
import { dateFormat, dayOf } from '../time'

const day = (d: Date) => Date.parse(dayOf(d))
const date = dateFormat({ dateStyle: 'medium' })

/** When an assignment ends, in words, and whether that is within a week (spec §4.1: expiry warnings). */
export function expiry(expiresAt: string | undefined, now: Date): { text: string; warn: boolean } {
  if (!expiresAt) return { text: 'No end date', warn: false }
  const end = new Date(expiresAt)
  if (end <= now) return { text: `Ended ${date.format(end)}`, warn: false }
  const days = (day(end) - day(now)) / 86_400_000
  if (days > 7) return { text: `Ends ${date.format(end)}`, warn: false }
  return { text: days === 0 ? 'Ends today' : days === 1 ? 'Ends tomorrow' : `Ends in ${days} days`, warn: true }
}

/** Group names by id, from the groups list; empty when it cannot be read. */
export type GroupNames = ReadonlyMap<string, string>

export function scopeText(scope: AssignmentScope, names: GroupNames = new Map()): string {
  if (scope.type === 'global') return 'Whole organisation'
  if (scope.type === 'groups') {
    const ids = scope.group_ids ?? []
    if (ids.length === 0) return 'No groups'
    const known = ids.flatMap((id) => names.get(id) ?? [])
    const below = scope.include_descendants ? ' and the groups below' : ''
    if (known.length === 0) return `${ids.length === 1 ? '1 group' : `${ids.length} groups`}${below}`
    const more = ids.length - known.length
    return `${ids.length === 1 ? 'Group' : 'Groups'} ${known.join(', ')}${more > 0 ? `, ${more} more` : ''}${below}`
  }
  const values = scope.values ?? []
  return `${values.length === 1 ? 'Cost centre' : 'Cost centres'} ${values.join(', ')}`
}

export const costCentres = (typed: string): string[] => [...new Set(typed.split(/[\s,]+/).filter(Boolean))]

/** Permissions of a role that only count in a whole-organisation assignment. */
export function ignoredWhenScoped(role: Role | undefined, categories: PermissionCategory[]): string[] {
  const global = new Set(categories.flatMap((c) => c.permissions.filter((p) => !p.scopeable).map((p) => p.name)))
  return (role?.effective ?? []).map((e) => e.permission).filter((p) => global.has(p))
}

/** A provider's group that holds a role, in words. It has no name here, only what the provider's tokens call it. */
const providerGroup = (type: string, id = '') => `${type === 'oidc_group' ? 'OpenID Connect' : 'Entra'} group ${id}`

/** Who an assignment is for, in words. */
export const who = (a: Pick<RoleAssignment, 'principal_type' | 'principal_id' | 'principal_name'>): string => {
  if (a.principal_type === 'iglu_group') return `Group ${a.principal_name}`
  return a.principal_type === 'user' ? a.principal_name : providerGroup(a.principal_type, a.principal_id)
}

/** What a role gives that the giver does not hold: a hint, since the server decides. */
export function missingToGive(role: Role | undefined, held: string[], scoped: boolean, categories: PermissionCategory[]): string[] {
  // A scoped assignment does not give these, so they are not asked of the giver.
  const skipped = scoped ? ignoredWhenScoped(role, categories) : []
  return (role?.effective ?? []).map((e) => e.permission).filter((p) => !held.includes(p) && !skipped.includes(p))
}

/** How an admin came to hold a role, in the admin directory (spec §4.1). */
export function heldThrough(role: AdminRole, names: GroupNames = new Map()): string {
  if (role.principal_type === 'user') return 'Given directly'
  if (role.principal_type === 'iglu_group') {
    const name = names.get(role.principal_id ?? '')
    return name ? `Through group ${name}` : 'Through a group'
  }
  return role.principal_type === 'emergency_list' ? 'From the emergency admin list' : `Through ${providerGroup(role.principal_type, role.principal_id)}`
}

export const adminSessions = (n: number): string => (n === 0 ? 'No admin session' : n === 1 ? '1 admin session' : `${n} admin sessions`)
