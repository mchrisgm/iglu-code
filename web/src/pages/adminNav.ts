import type { Me } from '../api/client'

type Section = {
  name: string
  to: string
  needs: string
  under: string
  /** Its heading and what it is for, on the Advanced page of Home settings. A part without one needs other people, so a home does not show it (home spec §44.3). */
  home?: [group: string, about: string]
}

/** The parts of the admin area, each with the permission that opens it and where its pages live. */
export const adminSections: Section[] = [
  { name: 'Roles & admins', to: '/admin/roles', needs: 'roles.read', under: '/admin/' },
  { name: 'Users', to: '/admin/users', needs: 'users.read', under: '/admin/users' },
  { name: 'Groups', to: '/admin/groups', needs: 'groups.read', under: '/admin/groups' },
  { name: 'Policies', to: '/admin/policies', needs: 'policies.read', under: '/admin/policies' },
  { name: 'Data sources', to: '/admin/data-sources', needs: 'policies.read', under: '/admin/data-sources', home: ['Igloos', 'Network drives, databases and online services to attach.'] },
  { name: 'Egress sets', to: '/admin/egress-sets', needs: 'policies.read', under: '/admin/egress-sets', home: ['Network', 'Lists of addresses that igloos may open.'] },
  { name: 'Package registries', to: '/admin/package-registries', needs: 'policies.read', under: '/admin/package-registries', home: ['Network', 'Where packages for Python, npm, Debian and others come from.'] },
  { name: 'Registry profiles', to: '/admin/package-profiles', needs: 'policies.read', under: '/admin/package-profiles', home: ['Network', 'Which registries an igloo uses.'] },
  { name: 'CA bundles', to: '/admin/ca-bundles', needs: 'policies.read', under: '/admin/ca-bundles', home: ['Network', 'Certificates that igloos trust.'] },
  { name: 'Secrets', to: '/admin/secrets', needs: 'policies.read', under: '/admin/secrets', home: ['Igloos', 'Passwords and keys that igloos may use, kept encrypted.'] },
  { name: 'Templates', to: '/admin/templates', needs: 'policies.read', under: '/admin/templates', home: ['Igloos', 'The systems that igloos are made from.'] },
  { name: 'Runtimes', to: '/admin/runtimes', needs: 'policies.read', under: '/admin/runtimes', home: ['Igloos', 'Versions of Python, Node.js, Go and other languages.'] },
  { name: 'Code quality', to: '/admin/code-quality', needs: 'policies.read', under: '/admin/code-quality', home: ['Work', 'Rules for formatting and checking code.'] },
  { name: 'AI providers', to: '/admin/ai-providers', needs: 'policies.read', under: '/admin/ai-providers', home: ['Work', 'The services that assistants in igloos use.'] },
  { name: 'Naming rules', to: '/admin/naming-rules', needs: 'policies.read', under: '/admin/naming-rules', home: ['Work', 'How repositories, igloos and sites are named.'] },
  { name: 'Repository locations', to: '/admin/repo-locations', needs: 'policies.read', under: '/admin/repo-locations', home: ['Work', 'Where new repositories are made.'] },
  { name: 'Branch protection', to: '/admin/branch-protection', needs: 'policies.read', under: '/admin/branch-protection', home: ['Work', 'What new repositories protect.'] },
  { name: 'Repository templates', to: '/admin/repo-templates', needs: 'policies.read', under: '/admin/repo-templates', home: ['Work', 'What new repositories start from.'] },
  { name: 'Downloads', to: '/admin/downloads', needs: 'policies.read', under: '/admin/downloads', home: ['Network', 'What is checked when a file leaves an igloo.'] },
  { name: 'Overrides', to: '/admin/overrides', needs: 'policies.read', under: '/admin/overrides' },
  { name: 'Change requests', to: '/admin/changes', needs: 'policies.read', under: '/admin/changes' },
  { name: 'Learning', to: '/admin/learning', needs: 'learning.report', under: '/admin/learning' },
  { name: 'Access reviews', to: '/admin/access-reviews', needs: 'reviews.manage', under: '/admin/access-reviews' },
  { name: 'Barriers & crossings', to: '/admin/barriers', needs: 'barriers.manage', under: '/admin/barriers' },
  { name: 'Integrations', to: '/admin/integrations', needs: 'integrations.manage', under: '/admin/integrations' },
  { name: 'Setup', to: '/admin/setup', needs: 'settings.manage', under: '/admin/setup' },
  { name: 'Settings', to: '/admin/settings', needs: 'system.read', under: '/admin/settings', home: ['Server', 'Every setting of Iglu, by category.'] },
  { name: 'Live', to: '/admin/live', needs: 'ops.live.view', under: '/admin/live', home: ['Server', 'What is running now.'] },
  { name: 'Problem reports', to: '/admin/problems', needs: 'igloos.support_access', under: '/admin/problems' },
  { name: 'Alerts', to: '/admin/alerts', needs: 'alerts.read', under: '/admin/alerts', home: ['Server', 'What Iglu tells you about, and how.'] },
  { name: 'Capacity', to: '/admin/capacity', needs: 'ops.live.view', under: '/admin/capacity', home: ['Server', 'How full your server is.'] },
  { name: 'Cluster', to: '/admin/cluster', needs: 'ops.live.view', under: '/admin/cluster', home: ['Server', 'The machines of your Proxmox.'] },
  { name: 'Upgrades', to: '/admin/upgrades', needs: 'upgrades.manage', under: '/admin/upgrades', home: ['Server', 'New versions of Iglu’s parts.'] },
  { name: 'Backups', to: '/admin/backups', needs: 'backups.manage', under: '/admin/backups', home: ['Igloos', 'The backups of your igloos on Proxmox.'] },
  { name: 'Exports', to: '/admin/exports', needs: 'igloos.export_any', under: '/admin/exports', home: ['Igloos', 'Igloos saved as files.'] },
  { name: 'Hosting', to: '/admin/hosting', needs: 'hosting.read_all', under: '/admin/hosting', home: ['Work', 'Every website, with its visits.'] },
  { name: 'Usage & chargeback', to: '/admin/usage', needs: 'usage.read_all', under: '/admin/usage', home: ['Records', 'What igloos used, day by day.'] },
  { name: 'Budgets', to: '/admin/budgets', needs: 'budgets.manage', under: '/admin/budgets' },
  { name: 'System status', to: '/admin/system', needs: 'system.read', under: '/admin/system', home: ['Server', 'Whether each part of Iglu works.'] },
  { name: 'Encryption status', to: '/admin/settings/encryption_storage', needs: 'system.read', under: '/admin/settings/encryption_storage', home: ['Server', 'What is encrypted, and with which key.'] },
  { name: 'Status page', to: '/admin/status', needs: 'status.manage', under: '/admin/status', home: ['Server', 'The page behind the dot in the top bar.'] },
  { name: 'Operations', to: '/admin/operations', needs: 'ops.freeze', under: '/admin/operations', home: ['Server', 'Stop everything at once, or pause new work.'] },
  { name: 'Audit log', to: '/admin/audit', needs: 'audit.read', under: '/admin/audit', home: ['Records', 'Everything that was done, and when.'] },
  { name: 'Command audit', to: '/admin/command-audit', needs: 'command_audit.read', under: '/admin/command-audit', home: ['Records', 'Commands typed in igloos, if you record them.'] },
  { name: 'Privacy', to: '/admin/privacy', needs: 'privacy.manage', under: '/admin/privacy', home: ['Records', 'How long records are kept.'] },
]

/** The part a page belongs to: the longest match, so the pages about roles are whatever is not another part's. */
export const adminSection = (pathname: string) =>
  adminSections.filter((section) => pathname.startsWith(section.under)).sort((a, b) => b.under.length - a.under.length)[0]

/** Whether this person can read a part of the admin area: its permission, for Groups and Learning owning a group (spec §5.1, §29.3), for barriers approving crossings (§5.9), for Operations any of its permissions (§15). */
export const opens = (me: Me, section: Section) =>
  (!me.home || !!section.home) &&
  (me.permissions.includes(section.needs) ||
    (section.needs === 'groups.read' && me.owns_groups) ||
    (section.needs === 'learning.report' && (me.owns_groups || me.permissions.includes('learning.manage'))) ||
    (section.needs === 'barriers.manage' && me.permissions.includes('barriers.cross_approve')) ||
    (section.needs === 'ops.freeze' && ['ops.emergency_stop', 'igloos.quarantine', 'igloos.control'].some((p) => me.permissions.includes(p))))

/** Where the Admin link leads: the first part of the admin area this person can read, if any. */
export const adminHome = (me: Me): string | undefined => adminSections.find((section) => opens(me, section))?.to

/** The pages of Home settings (home spec §44.3). The admin area is behind the last of them. */
export const homeSections = [
  { name: 'Features', to: '/home-settings' },
  { name: 'Passcode & devices', to: '/home-settings/passcode' },
  { name: 'Secure connection', to: '/home-settings/https' },
  { name: 'Proxmox', to: '/home-settings/proxmox' },
  { name: 'GitHub', to: '/home-settings/github' },
  { name: 'Backups', to: '/home-settings/backups' },
  { name: 'Advanced', to: '/home-settings/advanced' },
]
