import type { CatalogSecret } from '../api/client'

type Classification = CatalogSecret['classification']

/** A catalogue entry as the form holds it; owner_name labels the chosen owner. */
export type SecretDraft = Omit<CatalogSecret, 'version' | 'updated_at'>

/** The classification levels, most open first, with the badge each shows. */
export const classifications: { value: Classification; label: string; tone: 'neutral' | 'info' | 'danger' }[] = [
  { value: 'public', label: 'Public', tone: 'neutral' },
  { value: 'internal', label: 'Internal', tone: 'neutral' },
  { value: 'confidential', label: 'Confidential', tone: 'info' },
  { value: 'restricted', label: 'Restricted', tone: 'danger' },
]

export function draftOf(s: CatalogSecret | undefined): SecretDraft {
  if (!s) return { id: '', name: '', description: '', keyvault_secret_name: '', env_var: '', owner: '', owner_name: '', classification: 'confidential' }
  const { version: _v, updated_at: _u, ...draft } = s
  return draft
}

/** What the API takes: the id is in the path, or added on create. */
export function bodyOf(d: SecretDraft) {
  return {
    name: d.name.trim(),
    description: d.description.trim(),
    keyvault_secret_name: d.keyvault_secret_name.trim(),
    env_var: d.env_var.trim(),
    owner: d.owner,
    classification: d.classification,
  }
}

/** A variable name suggested from the entry's name: capitals, digits and underscores, starting with a letter. */
export function envVarFrom(name: string): string {
  const v = name.toUpperCase().replace(/[^A-Z0-9]+/g, '_').replace(/^_+|_+$/g, '').slice(0, 63)
  return v === '' || /^[A-Z]/.test(v) ? v : `X${v}`
}

/** A draft kept while the person signed in again, if it still has the form's shape. */
export function keptSecret(kept: unknown): SecretDraft | undefined {
  if (typeof kept !== 'object' || kept === null) return undefined
  const d = kept as Record<string, unknown>
  const strings = [d.id, d.name, d.description, d.keyvault_secret_name, d.env_var, d.owner, d.owner_name].every((v) => typeof v === 'string')
  return strings && classifications.some((c) => c.value === d.classification) ? (d as SecretDraft) : undefined
}
