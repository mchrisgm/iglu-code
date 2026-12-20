import type { components } from '../api/schema'

export type ObjectVersion = components['schemas']['ObjectVersion']
export type VersionedKind = 'policy' | 'egress_set' | 'package_registry' | 'ca_bundle' | 'package_profile' | 'role' | 'group' | 'override' | 'setting'

type KindInfo = { noun: string; page: (id: string) => string; edit: string; history?: (id: string) => string }

/** Each versioned kind (spec §13.2): what it is called, its page, and the permission that edits it. */
export const kinds: Record<VersionedKind, KindInfo> = {
  policy: { noun: 'policy', page: (id) => `/admin/policies/${id}`, edit: 'policies.propose' },
  egress_set: { noun: 'egress set', page: (id) => `/admin/egress-sets/${id}`, edit: 'catalog.egress.manage' },
  package_registry: { noun: 'registry', page: (id) => `/admin/package-registries/${id}`, edit: 'catalog.registries.manage' },
  ca_bundle: { noun: 'CA bundle', page: (id) => `/admin/ca-bundles/${id}`, edit: 'catalog.registries.manage' },
  package_profile: { noun: 'registry profile', page: (id) => `/admin/package-profiles/${id}`, edit: 'catalog.registries.manage' },
  role: { noun: 'role', page: (id) => `/admin/roles/${id}`, edit: 'roles.manage' },
  group: { noun: 'group', page: (id) => `/admin/groups/${id}`, edit: 'groups.manage' },
  override: { noun: 'override', page: (id) => `/admin/overrides/${id}`, edit: 'policies.propose' },
  setting: { noun: 'setting', page: () => '/admin/settings', edit: 'settings.manage', history: (key) => `/admin/settings/history/${key}` },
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
