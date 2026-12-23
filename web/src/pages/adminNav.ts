import type { Me } from '../api/client'

/** The parts of the admin area, each with the permission that opens it and where its pages live. */
export const adminSections = [
  { name: 'Roles & admins', to: '/admin/roles', needs: 'roles.read', under: '/admin/' },
  { name: 'Users', to: '/admin/users', needs: 'users.read', under: '/admin/users' },
  { name: 'Groups', to: '/admin/groups', needs: 'groups.read', under: '/admin/groups' },
  { name: 'Policies', to: '/admin/policies', needs: 'policies.read', under: '/admin/policies' },
  { name: 'Data sources', to: '/admin/data-sources', needs: 'policies.read', under: '/admin/data-sources' },
  { name: 'Egress sets', to: '/admin/egress-sets', needs: 'policies.read', under: '/admin/egress-sets' },
  { name: 'Package registries', to: '/admin/package-registries', needs: 'policies.read', under: '/admin/package-registries' },
  { name: 'Registry profiles', to: '/admin/package-profiles', needs: 'policies.read', under: '/admin/package-profiles' },
  { name: 'CA bundles', to: '/admin/ca-bundles', needs: 'policies.read', under: '/admin/ca-bundles' },
  { name: 'Secrets', to: '/admin/secrets', needs: 'policies.read', under: '/admin/secrets' },
  { name: 'Templates', to: '/admin/templates', needs: 'policies.read', under: '/admin/templates' },
  { name: 'Runtimes', to: '/admin/runtimes', needs: 'policies.read', under: '/admin/runtimes' },
  { name: 'Code quality', to: '/admin/code-quality', needs: 'policies.read', under: '/admin/code-quality' },
  { name: 'AI providers', to: '/admin/ai-providers', needs: 'policies.read', under: '/admin/ai-providers' },
  { name: 'Naming rules', to: '/admin/naming-rules', needs: 'policies.read', under: '/admin/naming-rules' },
  { name: 'Repository locations', to: '/admin/repo-locations', needs: 'policies.read', under: '/admin/repo-locations' },
  { name: 'Branch protection', to: '/admin/branch-protection', needs: 'policies.read', under: '/admin/branch-protection' },
  { name: 'Repository templates', to: '/admin/repo-templates', needs: 'policies.read', under: '/admin/repo-templates' },
  { name: 'Downloads', to: '/admin/downloads', needs: 'policies.read', under: '/admin/downloads' },
  { name: 'Overrides', to: '/admin/overrides', needs: 'policies.read', under: '/admin/overrides' },
  { name: 'Change requests', to: '/admin/changes', needs: 'policies.read', under: '/admin/changes' },
  { name: 'Learning', to: '/admin/learning', needs: 'learning.report', under: '/admin/learning' },
  { name: 'Access reviews', to: '/admin/access-reviews', needs: 'reviews.manage', under: '/admin/access-reviews' },
  { name: 'Barriers & crossings', to: '/admin/barriers', needs: 'barriers.manage', under: '/admin/barriers' },
  { name: 'Integrations', to: '/admin/integrations', needs: 'integrations.manage', under: '/admin/integrations' },
  { name: 'Setup', to: '/admin/setup', needs: 'settings.manage', under: '/admin/setup' },
  { name: 'Settings', to: '/admin/settings', needs: 'system.read', under: '/admin/settings' },
  { name: 'Live', to: '/admin/live', needs: 'ops.live.view', under: '/admin/live' },
  { name: 'Problem reports', to: '/admin/problems', needs: 'igloos.support_access', under: '/admin/problems' },
  { name: 'Alerts', to: '/admin/alerts', needs: 'alerts.read', under: '/admin/alerts' },
  { name: 'Capacity', to: '/admin/capacity', needs: 'ops.live.view', under: '/admin/capacity' },
  { name: 'Cluster', to: '/admin/cluster', needs: 'ops.live.view', under: '/admin/cluster' },
  { name: 'Upgrades', to: '/admin/upgrades', needs: 'upgrades.manage', under: '/admin/upgrades' },
  { name: 'Backups', to: '/admin/backups', needs: 'backups.manage', under: '/admin/backups' },
  { name: 'Exports', to: '/admin/exports', needs: 'igloos.export_any', under: '/admin/exports' },
  { name: 'Hosting', to: '/admin/hosting', needs: 'hosting.read_all', under: '/admin/hosting' },
  { name: 'Usage & chargeback', to: '/admin/usage', needs: 'usage.read_all', under: '/admin/usage' },
  { name: 'Budgets', to: '/admin/budgets', needs: 'budgets.manage', under: '/admin/budgets' },
  { name: 'System status', to: '/admin/system', needs: 'system.read', under: '/admin/system' },
  { name: 'Encryption status', to: '/admin/settings/encryption_storage', needs: 'system.read', under: '/admin/settings/encryption_storage' },
  { name: 'Status page', to: '/admin/status', needs: 'status.manage', under: '/admin/status' },
  { name: 'Operations', to: '/admin/operations', needs: 'ops.freeze', under: '/admin/operations' },
  { name: 'Audit log', to: '/admin/audit', needs: 'audit.read', under: '/admin/audit' },
  { name: 'Command audit', to: '/admin/command-audit', needs: 'command_audit.read', under: '/admin/command-audit' },
  { name: 'Privacy', to: '/admin/privacy', needs: 'privacy.manage', under: '/admin/privacy' },
]

/** The part a page belongs to: the longest match, so the pages about roles are whatever is not another part's. */
export const adminSection = (pathname: string) =>
  adminSections.filter((section) => pathname.startsWith(section.under)).sort((a, b) => b.under.length - a.under.length)[0]

/** Whether this person can read a part of the admin area: its permission, for Groups and Learning owning a group (spec §5.1, §29.3), for barriers approving crossings (§5.9), for Operations any of its permissions (§15). */
export const opens = (me: Me, section: (typeof adminSections)[number]) =>
  me.permissions.includes(section.needs) ||
  (section.needs === 'groups.read' && me.owns_groups) ||
  (section.needs === 'learning.report' && (me.owns_groups || me.permissions.includes('learning.manage'))) ||
  (section.needs === 'barriers.manage' && me.permissions.includes('barriers.cross_approve')) ||
  (section.needs === 'ops.freeze' && ['ops.emergency_stop', 'igloos.quarantine', 'igloos.control'].some((p) => me.permissions.includes(p)))

/** Where the Admin link leads: the first part of the admin area this person can read, if any. */
export const adminHome = (me: Me): string | undefined => adminSections.find((section) => opens(me, section))?.to
