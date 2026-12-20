/** What each readiness check covers, in words (spec §19.1). */
const checks: Record<string, string> = {
  database: 'Database',
  migrations: 'Database schema up to date',
  proxmox: 'Proxmox',
  entra: 'Microsoft sign-in keys',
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

export const checkName = (name: string) => checks[name] ?? name
export const workerName = (name: string) => workers[name] ?? name
