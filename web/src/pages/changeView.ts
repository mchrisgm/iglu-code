import type { components } from '../api/schema'

export type ChangeRequest = components['schemas']['ChangeRequest']
export type ChangeImpact = components['schemas']['ChangeImpact']
export type Queue = 'awaiting' | 'review' | 'mine' | 'all'

const titles: Record<string, string> = {
  createPolicy: 'Create a policy',
  changePolicy: 'Change a policy',
  deletePolicy: 'Delete a policy',
  attachGroupPolicy: 'Attach a policy to a group',
  detachGroupPolicy: 'Detach a policy from a group',
  putOverride: 'Set a person’s override',
  deleteOverride: 'Remove a person’s override',
  setGroupValue: 'Set a group’s value for a setting',
  changeSettings: 'Change settings',
  createRole: 'Create a role',
  changeRole: 'Change a role',
  deleteRole: 'Delete a role',
  createRoleAssignment: 'Assign a role',
  deleteRoleAssignment: 'Remove a role assignment',
  createGroup: 'Create a group',
  changeGroup: 'Change a group',
  deleteGroup: 'Delete a group',
  addGroupLink: 'Link a group to an external group',
  removeGroupLink: 'Unlink a group from an external group',
  addGroupMembers: 'Add members to a group',
  importGroupMembers: 'Import a group’s members',
  removeGroupMember: 'Remove a member from a group',
  createEgressSet: 'Create an egress set',
  changeEgressSet: 'Change an egress set',
  deleteEgressSet: 'Delete an egress set',
  createPackageRegistry: 'Add a package registry',
  changePackageRegistry: 'Change a package registry',
  deletePackageRegistry: 'Delete a package registry',
  createCABundle: 'Add a CA bundle',
  changeCABundle: 'Change a CA bundle',
  deleteCABundle: 'Delete a CA bundle',
  createPackageProfile: 'Create a registry profile',
  changePackageProfile: 'Change a registry profile',
  deletePackageProfile: 'Delete a registry profile',
  createCatalogSecret: 'Add a secret to the catalogue',
  changeCatalogSecret: 'Change a secret in the catalogue',
  deleteCatalogSecret: 'Remove a secret from the catalogue',
  setTemplateStatus: 'Set a template version’s status',
  importConfig: 'Import configuration',
}

/** What a request does, in words: "Change a policy". An operation added later reads from its name. */
export const changeTitle = (cr: Pick<ChangeRequest, 'operation'>): string => titles[cr.operation] ?? cr.operation.replace(/([A-Z])/g, ' $1').replace(/^./, (c) => c.toUpperCase())

/** Keys that change on every save and say nothing about the change. */
const noise = new Set(['version', 'created_at', 'updated_at', 'updated_by', 'changed_at', 'changed_by', 'attached'])

export type DiffRow = { path: string; from?: unknown; to?: unknown }

/** The fields that differ between the object before and after, by dotted path. Lists compare whole. */
export function diffOf(before: unknown, after: unknown): DiffRow[] {
  const rows: DiffRow[] = []
  const walk = (a: unknown, b: unknown, path: string) => {
    if (isObject(a) || isObject(b)) {
      const x = isObject(a) ? a : {}
      const y = isObject(b) ? b : {}
      for (const key of [...new Set([...Object.keys(x), ...Object.keys(y)])].sort()) {
        if (path === '' && noise.has(key)) continue
        // A person or group shows by name; its id beside the name says nothing more.
        if (path !== '' && key === 'id' && ('name' in x || 'name' in y)) continue
        walk(x[key], y[key], path ? `${path}.${key}` : key)
      }
      return
    }
    const blank = (v: unknown) => v === undefined || v === null || v === ''
    if (!(blank(a) && blank(b)) && JSON.stringify(a) !== JSON.stringify(b)) rows.push({ path, from: a, to: b })
  }
  walk(before, after, '')
  return rows
}

export type ImportStep = components['schemas']['ImportStep']
export type StandIn = { ref: string; replacement: string }

const stepWords: Record<ImportStep['action'], string> = { create: 'Create', update: 'Change', delete: 'Delete', keep_both: 'Add beside the one here', skip: 'Leave as it is' }

/** What an import does with one object, in words. */
export const stepWord = (step: ImportStep): string => stepWords[step.action]

/** What an import does object by object, and who or what stands in for a reference it cannot find; nothing for any other change. */
export function importOf(cr: Pick<ChangeRequest, 'operation' | 'body' | 'after'>): { steps: ImportStep[]; standIns: StandIn[] } | undefined {
  if (cr.operation !== 'importConfig') return undefined
  const { applied } = (cr.after ?? {}) as { applied?: ImportStep[] }
  const { mappings } = (cr.body ?? {}) as { mappings?: StandIn[] }
  return { steps: applied ?? [], standIns: mappings ?? [] }
}

const isObject = (v: unknown): v is Record<string, unknown> => typeof v === 'object' && v !== null && !Array.isArray(v)

/** A value as a person reads it. */
export function shown(v: unknown): string {
  if (v === undefined || v === null || v === '') return '—'
  if (typeof v === 'boolean') return v ? 'Yes' : 'No'
  if (Array.isArray(v)) return v.length === 0 ? 'None' : v.map((e) => (typeof e === 'object' ? JSON.stringify(e) : String(e))).join(', ')
  if (typeof v === 'object') return JSON.stringify(v)
  return String(v)
}

const plural = new Intl.PluralRules('en')
export const counted = (n: number, one: string, other: string) => `${n} ${plural.select(n) === 'one' ? one : other}`

/** One line on who and what a change reaches, or nothing when it moves no one. */
export function reach(impact: ChangeImpact | undefined): string {
  if (!impact) return ''
  const parts = [
    impact.people.count && counted(impact.people.count, 'person', 'people'),
    impact.groups.count && counted(impact.groups.count, 'group', 'groups'),
    impact.igloos.count && counted(impact.igloos.count, 'igloo', 'igloos'),
  ].filter(Boolean)
  return parts.length ? `Reaches ${parts.join(', ')}` : 'Changes no one’s access'
}

/** The queues a person sees, in order: approvers first get what waits for them. */
export function queuesFor(approves: boolean): { queue: Queue; label: string }[] {
  const mine = { queue: 'mine' as const, label: 'My requests' }
  const all = { queue: 'all' as const, label: 'All' }
  return approves ? [{ queue: 'awaiting', label: 'Awaiting my approval' }, { queue: 'review', label: 'Needs review' }, mine, all] : [mine, all]
}

/** The queue a link names, if this person has it; otherwise their first. */
export function queueFrom(search: string, approves: boolean): Queue {
  const asked = new URLSearchParams(search).get('queue')
  const queues = queuesFor(approves)
  return queues.find((q) => q.queue === asked)?.queue ?? queues[0].queue
}
