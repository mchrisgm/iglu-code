/** What each readiness check covers, in words (spec §19.1). */
const checks: Record<string, string> = {
  database: 'Database',
  migrations: 'Database schema up to date',
  proxmox: 'Proxmox',
  entra: 'Microsoft sign-in keys',
  oidc: 'OpenID Connect sign-in keys',
  workers: 'Background workers',
}

/** What each background worker does, in words. */
const workers: Record<string, string> = {
  'audit-check': 'Daily audit chain check',
  'audit-file': 'Audit file copy',
  entitlements: 'Entitlement change listener',
  provisioner: 'Igloo builds',
  reconciler: 'Igloo reconcile loop',
  reminders: 'Timed notices',
  sessions: 'Ended-session sweep',
  settings: 'Settings reload',
  'status-export': 'Status page static copy',
  'status-history': 'Status page history',
  'token-refresh': 'Sign-in account checks',
}

/** What an Iglu server does among those that share the database (spec §15.3). */
export const serverRole = {
  leader: { tone: 'info', label: 'Leads' },
  standby: { tone: 'neutral', label: 'Standing by' },
  lost: { tone: 'danger', label: 'Silent' },
} as const

export const databaseRole = { primary: 'Primary', replica: 'Replica: nothing can be saved', unreachable: 'It does not answer' } as const

export const checkName = (name: string) => checks[name] ?? name
export const workerName = (name: string) => workers[name] ?? name
