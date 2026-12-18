import type { Entitlement, EntitlementStep, PolicyKind, SettingCategory, SettingDefinition, SettingGroupValue } from '../api/client'

/** A policy as the editor holds it until it is saved. */
export type PolicyDraft = { name: string; description: string; kind: PolicyKind; fields: Record<string, unknown> }

export const newDraft = (): PolicyDraft => ({ name: '', description: '', kind: 'grant', fields: {} })

/** The fields a policy does not set yet, by category in the dashboard's order. */
export function addable(defs: SettingDefinition[], categories: SettingCategory[], set: Record<string, unknown>): [SettingCategory, SettingDefinition[]][] {
  return categories.map((c) => [c, defs.filter((d) => d.category === c.id && !(d.key in set))] as [SettingCategory, SettingDefinition[]]).filter(([, ds]) => ds.length > 0)
}

const isRecord = (v: unknown): v is Record<string, unknown> => typeof v === 'object' && v !== null && !Array.isArray(v)

/** A draft kept in the tab across a sign-in, checked again: session storage is not ours alone. */
export function keptDraft(kept: unknown, defs: SettingDefinition[]): PolicyDraft | undefined {
  if (!isRecord(kept) || typeof kept.name !== 'string' || typeof kept.description !== 'string' || !isRecord(kept.fields)) return undefined
  if (kept.kind !== 'grant' && kept.kind !== 'restrict') return undefined
  const fields = Object.fromEntries(Object.entries(kept.fields).filter(([key]) => defs.some((d) => d.key === key)))
  return { name: kept.name, description: kept.description, kind: kept.kind, fields }
}

/** The step that decided a value: the last one that changed it. */
export const decidedBy = (e: Entitlement): EntitlementStep => [...e.steps].reverse().find((s) => s.changed) ?? e.steps[0]

/** The fields a group's policies decide, as its Effective settings list them; defaults and global values are left out. */
export function decided(fields: Entitlement[]): { field: Entitlement; step: EntitlementStep }[] {
  return fields.map((field) => ({ field, step: decidedBy(field) })).filter(({ step }) => step.layer !== 'default' && step.layer !== 'global')
}

/** Where a value came from, in words. */
export function fromWords(step: EntitlementStep): string {
  switch (step.layer) {
    case 'grant':
      return `Granted by ${step.policy} v${step.version}, through ${step.group}`
    case 'restrict':
      return `Capped by ${step.policy} v${step.version}, through ${step.group}`
    case 'override':
      return `Set for this person by an override: ${step.reason}`
    case 'temporary_grant':
      return `Raised for this person by an approved access request: ${step.reason}`
    case 'ceiling':
      return 'Held to the global ceiling'
    case 'rule':
      return `Turned off: ${step.reason}`
    default:
      return step.layer === 'global' ? 'The global value' : 'The default'
  }
}

const plural = new Intl.PluralRules('en')

/** A group's value for a setting: the policy that holds it and whom it reaches (spec §5.7). */
export function groupValueWords(row: SettingGroupValue): string {
  const reach = row.users === 0 ? 'nobody yet' : `${row.users} ${plural.select(row.users) === 'one' ? 'person' : 'people'}`
  return `Through ${row.policy} v${row.version} · ${reach}`
}

/** The name the server gives a policy made for one group's value, cut as it cuts it. */
export const newPolicyName = (group: string, setting: string) => [...`${group} · ${setting}`].slice(0, 80).join('')
