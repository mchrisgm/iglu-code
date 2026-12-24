import type { components } from '../api/schema'

export type ObjectVersion = components['schemas']['ObjectVersion']
export type VersionedKind = 'policy' | 'egress_set' | 'data_source' | 'package_registry' | 'ca_bundle' | 'package_profile' | 'code_quality_profile' | 'ai_provider' | 'naming_rule' | 'repo_location' | 'branch_protection_profile' | 'repo_template' | 'role' | 'group' | 'group_quota' | 'override' | 'setting' | 'barrier' | 'dlp_pattern' | 'anomaly_rule' | 'tutorial' | 'secret' | 'group_policies' | 'role_assignment' | 'usage_rates' | 'budget' | 'template_version' | 'runtime_version' | 'status_component' | 'ticket_integration' | 'ticket_mapping'

type KindInfo = { noun: string; page: (id: string) => string; edit: string; history?: (id: string) => string; exports?: ExportKind }

/** Each versioned kind (spec §13.2): what it is called, its page, and the permission that edits it. */
export const kinds: Record<VersionedKind, KindInfo> = {
  policy: { noun: 'policy', page: (id) => `/admin/policies/${id}`, edit: 'policies.propose', exports: 'policies' },
  egress_set: { noun: 'egress set', page: (id) => `/admin/egress-sets/${id}`, edit: 'catalog.egress.manage', exports: 'egress-sets' },
  data_source: { noun: 'data source', page: (id) => `/admin/data-sources/${id}`, edit: 'catalog.data.manage', exports: 'data-sources' },
  package_registry: { noun: 'registry', page: (id) => `/admin/package-registries/${id}`, edit: 'catalog.registries.manage', exports: 'package-registries' },
  ca_bundle: { noun: 'CA bundle', page: (id) => `/admin/ca-bundles/${id}`, edit: 'catalog.registries.manage', exports: 'ca-bundles' },
  package_profile: { noun: 'registry profile', page: (id) => `/admin/package-profiles/${id}`, edit: 'catalog.registries.manage', exports: 'package-profiles' },
  code_quality_profile: { noun: 'code-quality profile', page: (id) => `/admin/code-quality/${id}`, edit: 'settings.manage', exports: 'code-quality-profiles' },
  ai_provider: { noun: 'AI provider', page: (id) => `/admin/ai-providers/${id}`, edit: 'catalog.ai.manage', exports: 'ai-providers' },
  naming_rule: { noun: 'naming rule', page: (id) => `/admin/naming-rules/${id}`, edit: 'catalog.projects.manage', exports: 'naming-rules' },
  repo_location: { noun: 'repository location', page: (id) => `/admin/repo-locations/${id}`, edit: 'catalog.projects.manage', exports: 'repo-locations' },
  branch_protection_profile: { noun: 'branch protection profile', page: (id) => `/admin/branch-protection/${id}`, edit: 'catalog.projects.manage', exports: 'branch-protection-profiles' },
  repo_template: { noun: 'repository template', page: (id) => `/admin/repo-templates/${id}`, edit: 'catalog.projects.manage', exports: 'repo-templates' },
  role: { noun: 'role', page: (id) => `/admin/roles/${id}`, edit: 'roles.manage', exports: 'roles' },
  group: { noun: 'group', page: (id) => `/admin/groups/${id}`, edit: 'groups.manage', exports: 'groups' },
  group_quota: { noun: 'group’s quotas', page: (id) => `/admin/groups/${id}/quotas`, edit: 'groups.manage', history: (id) => `/admin/groups/${id}/quotas/changes` },
  group_policies: { noun: 'group’s policies', page: (id) => `/admin/groups/${id}`, edit: 'policies.propose', history: (id) => `/admin/groups/${id}/policies/history` },
  role_assignment: { noun: 'role assignment', page: () => '/admin/assignments', edit: 'roles.assign', history: (id) => `/admin/assignments/${id}/history` },
  budget: { noun: 'budget', page: (id) => `/admin/groups/${id}/budget`, edit: 'budgets.manage', history: (id) => `/admin/groups/${id}/budget/history` },
  usage_rates: { noun: 'rates', page: () => '/admin/usage/rates', edit: 'rates.propose', history: (id) => `/admin/usage/rates/${id}/history` },
  template_version: { noun: 'template version', page: () => '/admin/templates', edit: 'catalog.templates.manage', history: (id) => `/admin/templates/${id}/history` },
  runtime_version: { noun: 'runtime version', page: () => '/admin/runtimes', edit: 'settings.manage', history: (id) => `/admin/runtimes/${id}/history` },
  status_component: { noun: 'component’s state', page: () => '/admin/status', edit: 'status.manage', history: (id) => `/admin/status/${id}/history` },
  ticket_integration: { noun: 'ticketing connection', page: (id) => `/admin/integrations/${id}`, edit: 'integrations.manage', exports: 'ticket-integrations' },
  ticket_mapping: { noun: 'ticket mapping', page: (id) => `/admin/integrations/mappings/${id}`, edit: 'integrations.manage', exports: 'ticket-mappings' },
  override: { noun: 'override', page: (id) => `/admin/overrides/${id}`, edit: 'policies.propose' },
  dlp_pattern: { noun: 'DLP pattern', page: (id) => `/admin/downloads/patterns/${id}`, edit: 'catalog.dlp.manage', exports: 'dlp-patterns' },
  anomaly_rule: { noun: 'anomaly rule', page: (id) => `/admin/alerts/rules/${id}`, edit: 'alerts.manage', exports: 'anomaly-rules' },
  secret: { noun: 'secret', page: (id) => `/admin/secrets/${id}`, edit: 'catalog.secrets.manage', exports: 'secrets-catalog' },
  barrier: { noun: 'barrier', page: (id) => `/admin/barriers/${id}`, edit: 'barriers.manage' },
  tutorial: { noun: 'tutorial', page: (id) => `/admin/learning/tutorials/${id}`, edit: 'learning.manage', exports: 'tutorials' },
  setting: { noun: 'setting', page: () => '/admin/settings', edit: 'settings.manage', history: (key) => `/admin/settings/history/${key}` },
}

/** What "Export as YAML" can export (spec §13.4): a settings category or one object. */
export type ExportKind =
  | 'settings'
  | 'policies'
  | 'groups'
  | 'roles'
  | 'role-assignments'
  | 'egress-sets'
  | 'data-sources'
  | 'package-registries'
  | 'package-profiles'
  | 'ca-bundles'
  | 'code-quality-profiles'
  | 'ai-providers'
  | 'dlp-patterns'
  | 'anomaly-rules'
  | 'secrets-catalog'
  | 'templates'
  | 'access-reviews'
  | 'naming-rules'
  | 'repo-locations'
  | 'branch-protection-profiles'
  | 'repo-templates'
  | 'tutorials'
  | 'pending-users'
  | 'ticket-integrations'
  | 'ticket-mappings'

/** The address that downloads one object, or one settings category, as the YAML file a bundle would hold (`GET /api/admin/{type}/{slug}/export`). */
export function exportPath(kind: ExportKind, id: string, options: { entitlements?: boolean } = {}): string {
  const path = `/api/admin/${kind}/${encodeURIComponent(id)}/export`
  return options.entitlements ? `${path}?entitlements=true` : path
}

/** The History tab sits under the object's own page, so the admin section stays the object's. */
export const historyPath = (kind: VersionedKind, id: string) => kinds[kind].history?.(encodeURIComponent(id)) ?? `${kinds[kind].page(encodeURIComponent(id))}/history`

/** The pair compared first: the latest version against the one before it, or the only one against nothing. */
export function defaultPair(versions: Pick<ObjectVersion, 'version'>[]): { from?: number; to?: number } {
  return { to: versions[0]?.version, from: versions[1]?.version }
}

/** The name an object had in a version, for the heading once the object is gone. */
export function nameIn(content: Record<string, unknown> | undefined): string | undefined {
  const name = content?.name ?? content?.user
  return typeof name === 'string' && name !== '' ? name : undefined
}

/** Whether a version can be rolled back to: not a deletion, not the latest, and the object still exists. */
export const canRollBack = (v: Pick<ObjectVersion, 'version' | 'deleted'>, latest: Pick<ObjectVersion, 'version' | 'deleted'> | undefined): boolean =>
  !v.deleted && latest !== undefined && !latest.deleted && v.version !== latest.version
