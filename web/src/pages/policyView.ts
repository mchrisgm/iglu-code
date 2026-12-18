import type { PolicyKind, SettingCategory, SettingDefinition } from '../api/client'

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
