import type { PackageEcosystem, PackageRegistry, PackageRegistryAuth } from '../api/client'

/** The package managers a registry may serve, with the tools each covers (spec §9.1). */
export const ecosystems: { id: PackageEcosystem; label: string }[] = [
  { id: 'pip', label: 'pip (also uv, poetry, pipenv)' },
  { id: 'npm', label: 'npm (also yarn, pnpm)' },
  { id: 'apt', label: 'apt' },
  { id: 'conda', label: 'conda' },
  { id: 'maven', label: 'Maven' },
  { id: 'gradle', label: 'Gradle' },
  { id: 'nuget', label: 'NuGet' },
  { id: 'go', label: 'Go modules' },
  { id: 'cargo', label: 'Cargo' },
  { id: 'cran', label: 'CRAN' },
  { id: 'openvsx', label: 'Open VSX (VS Code extensions)' },
]

export const authTypes: { id: PackageRegistryAuth; label: string }[] = [
  { id: 'none', label: 'None' },
  { id: 'basic', label: 'User name and password' },
  { id: 'bearer', label: 'Token' },
  { id: 'netrc', label: 'netrc entry' },
]

/** A registry as the form holds it. */
export type RegistryDraft = Omit<PackageRegistry, 'host' | 'version' | 'updated_at'>

export function draftOf(r: PackageRegistry | undefined): RegistryDraft {
  if (!r) return { id: '', name: '', ecosystem: 'pip', url: '', auth: 'none', secret_name: '', ca_bundle: '', trusted_host: false, public_upstream: false, notes: '', enabled: true }
  const { host: _host, version: _version, updated_at: _updated, ...draft } = r
  return draft
}

/** What the API takes: no id (it is in the path or added on create), and no secret name without credentials. */
export function bodyOf(d: RegistryDraft) {
  const { id: _id, ...rest } = d
  return { ...rest, name: d.name.trim(), url: d.url.trim(), secret_name: d.auth === 'none' ? '' : d.secret_name.trim() }
}

const text = (v: unknown): v is string => typeof v === 'string'
const flag = (v: unknown): v is boolean => typeof v === 'boolean'

/** A draft kept while the person signed in again, if it still has the form's shape. */
export function keptRegistry(kept: unknown): RegistryDraft | undefined {
  if (typeof kept !== 'object' || kept === null) return undefined
  const d = kept as Record<string, unknown>
  if (![d.id, d.name, d.url, d.secret_name, d.ca_bundle, d.notes].every(text) || ![d.trusted_host, d.public_upstream, d.enabled].every(flag)) return undefined
  if (!ecosystems.some((e) => e.id === d.ecosystem) || !authTypes.some((a) => a.id === d.auth)) return undefined
  return d as RegistryDraft
}
