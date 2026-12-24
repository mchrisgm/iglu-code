import type { ConfigGit, ExportSelection, ImportRequest, ImportValidation } from '../api/client'

type Kind = NonNullable<ExportSelection['kinds']>[number]

/** The object types a bundle can hold, as the export form lists them (spec §13.4). */
export const exportKinds: { id: Kind; label: string }[] = [
  { id: 'policies', label: 'Policies' },
  { id: 'groups', label: 'Groups, their pooled quotas and budgets' },
  { id: 'barriers', label: 'Information barriers' },
  { id: 'overrides', label: 'User overrides' },
  { id: 'roles', label: 'Roles' },
  { id: 'role_assignments', label: 'Role assignments' },
  { id: 'egress_sets', label: 'Egress sets' },
  { id: 'package_registries', label: 'Package registries' },
  { id: 'package_profiles', label: 'Package profiles' },
  { id: 'ca_bundles', label: 'CA bundles' },
  { id: 'code_quality_profiles', label: 'Code-quality profiles' },
  { id: 'naming_rules', label: 'Naming rules' },
  { id: 'branch_protection_profiles', label: 'Branch protection profiles' },
  { id: 'repo_locations', label: 'Repository locations' },
  { id: 'repo_templates', label: 'Repository templates' },
  { id: 'runtimes', label: 'Runtime catalogue' },
  { id: 'ai_providers', label: 'AI providers' },
  { id: 'dlp_patterns', label: 'DLP patterns' },
  { id: 'anomaly_rules', label: 'Anomaly rules' },
  { id: 'secrets', label: 'Secrets catalogue' },
  { id: 'data_sources', label: 'Data sources' },
  { id: 'templates', label: 'Template metadata' },
  { id: 'access_reviews', label: 'Access review definitions' },
  { id: 'pending_users', label: 'Invitations' },
  { id: 'igloos', label: 'Igloo configurations and presets' },
  { id: 'tutorials', label: 'Custom tutorials and their images' },
  { id: 'projects', label: 'Projects' },
  { id: 'status_components', label: 'Status page overrides' },
  { id: 'usage_rates', label: 'Usage rates' },
  { id: 'ticket_integrations', label: 'Ticketing connections' },
  { id: 'ticket_mappings', label: 'Requests that make tickets' },
]

/** What the export form holds. */
export type ExportChoice = { everything: boolean; settings: boolean; kinds: Kind[]; members: boolean; packs: boolean; format: 'yaml' | 'json'; categories: string[]; allVersions: boolean }

export const firstExport: ExportChoice = { everything: true, settings: true, kinds: [], members: false, packs: false, format: 'yaml', categories: [], allVersions: false }

/** The selection the export route takes, or undefined when nothing is chosen. */
export function exportSelection(c: ExportChoice): ExportSelection | undefined {
  const kinds = c.everything ? exportKinds.map((k) => k.id) : c.kinds
  const settings = c.everything || c.settings
  if (!settings && kinds.length === 0) return undefined
  return {
    // No category ticked, or Everything: all of them.
    ...(settings && { settings: c.everything || c.categories.length === 0 ? ['all'] : c.categories }),
    ...(kinds.length > 0 && { kinds }),
    ...(c.members && kinds.includes('groups') && { group_members: true }),
    ...(c.packs && kinds.includes('repo_templates') && { starter_packs: true }),
    ...(c.allVersions && kinds.includes('policies') && { policy_versions: 'all' as const }),
    format: c.format,
  }
}

type Mapping = ImportValidation['mappings'][number]

/** A mapping's key in the choices. */
export const mappingKey = (m: Pick<Mapping, 'type' | 'ref'>) => `${m.type}\u0000${m.ref}`

/** Whether a mapping is a name kept as written unless replaced: a secret's in the secrets store or a Proxmox storage's. */
export const nameOnly = (m: Pick<Mapping, 'type'>) => m.type === 'key_vault' || m.type === 'storage'

/** What the person chose on a validated bundle. A mapping not chosen yet is absent; '' leaves the reference out. */
export type ImportChoice = {
  skipped: Record<string, boolean>
  strategy: ImportRequest['strategy']
  mirror: boolean
  mappings: Record<string, string>
  values: Record<string, string>
  acceptUntrusted: boolean
}

export const firstImport: ImportChoice = { skipped: {}, strategy: 'skip', mirror: false, mappings: {}, values: {}, acceptUntrusted: false }

/** Whether an object goes in the import: what to create or update unless left out, and deletes only in mirror mode. */
export function applies(o: ImportValidation['objects'][number], c: ImportChoice): boolean {
  if (c.skipped[o.path] || o.action === 'unchanged') return false
  return o.action !== 'delete' || c.mirror
}

/** The number of objects by action. */
export function tally(v: ImportValidation): Record<ImportValidation['objects'][number]['action'], number> {
  const out = { create: 0, update: 0, unchanged: 0, delete: 0 }
  for (const o of v.objects) out[o.action]++
  return out
}

/** What stops the import, in words; empty when it can be proposed. */
export function blockers(v: ImportValidation, c: ImportChoice): string[] {
  const out: string[] = []
  if (v.problems.length > 0) out.push('The bundle has problems this Iglu cannot import past.')
  if (v.signature.status !== 'trusted' && !c.acceptUntrusted) out.push('Confirm that you trust where this bundle came from.')
  const open = v.mappings.filter((m) => !nameOnly(m) && c.mappings[mappingKey(m)] === undefined).length
  if (open > 0) out.push(`Choose a replacement for ${open === 1 ? 'one reference' : `${open} references`} this Iglu cannot find.`)
  if (!v.objects.some((o) => applies(o, c))) out.push('Nothing is chosen to import.')
  return out
}

/** A redacted setting's value as typed: JSON when it reads as JSON, otherwise text. */
function valueOf(typed: string): unknown {
  try {
    return JSON.parse(typed)
  } catch {
    return typed
  }
}

/** The import route's body. */
export function importRequest(v: ImportValidation, c: ImportChoice): ImportRequest {
  const values: Record<string, unknown> = {}
  for (const key of v.redacted) if (c.values[key]?.trim()) values[key] = valueOf(c.values[key].trim())
  return {
    import_id: v.id ?? '',
    objects: v.objects.filter((o) => applies(o, c)).map((o) => o.path),
    strategy: c.strategy,
    mirror: c.mirror,
    mappings: v.mappings.map((m) => ({ type: m.type, ref: m.ref, replacement: c.mappings[mappingKey(m)] ?? '' })),
    ...(Object.keys(values).length > 0 && { values }),
    ...(v.signature.status !== 'trusted' && { accept_untrusted: c.acceptUntrusted }),
  }
}

/** What a signature status means, for its badge. */
export const signatureLabel: Record<ImportValidation['signature']['status'], { text: string; tone: 'info' | 'danger' }> = {
  trusted: { text: 'Signed by this Iglu', tone: 'info' },
  foreign: { text: 'Signed by another key', tone: 'danger' },
  unsigned: { text: 'Not signed', tone: 'danger' },
}

/** What happened to a file in the configuration repository, for its badge. */
export const driftLabel: Record<ConfigGit['drift'][number]['change'], { text: string; tone: 'info' | 'danger' }> = {
  edited: { text: 'Edited', tone: 'info' },
  added: { text: 'Added', tone: 'info' },
  removed: { text: 'Removed', tone: 'danger' },
}
