import type { components } from '../api/schema'
import { timeZone } from '../time'

export type MyData = components['schemas']['MyData']
export type RetentionPeriod = components['schemas']['RetentionPeriod']
export type Erasure = components['schemas']['Erasure']
export type ErasureCheck = components['schemas']['ErasureCheck']
export type PurgeRun = components['schemas']['PurgeRun']

/** What each section of a person's records is, in words, in the order pages show them. */
export const holdLabels: [string, string][] = [
  ['profile', 'Your profile'],
  ['identities', 'Sign-in accounts'],
  ['groups', 'Group memberships'],
  ['groups_owned', 'Groups you own'],
  ['projects', 'Projects you own or work on'],
  ['roles', 'Roles'],
  ['sessions', 'Signed-in sessions'],
  ['igloos', 'Igloos'],
  ['shares', 'Igloos you share, or others share with you'],
  ['support_access', 'Support access you have to igloos'],
  ['transfer_offers', 'Igloos offered to you or by you'],
  ['igloo_exports', 'Full exports of your igloos, or that you made'],
  ['jobs', 'Jobs'],
  ['job_runs', 'Runs of your jobs'],
  ['tutorials', 'Tutorials you started or passed'],
  ['training_due', 'Training due'],
  ['onboarding', 'Your onboarding'],
  ['search', 'Pinned and recent search results'],
  ['downloads', 'Download requests'],
  ['download_decisions', 'Download decisions you made'],
  ['access_requests', 'Access requests you made or decided'],
  ['change_requests', 'Change requests you made or decided'],
  ['data_access_requests', 'Data access requests you made or decided'],
  ['data_access_grants', 'Data access grants'],
  ['usage', 'Days of egress usage'],
  ['metered', 'What your igloos had and used, by day'],
  ['data_usage', 'Days of data source usage'],
  ['notifications', 'Notifications'],
  ['alerts', 'Closed alerts about you'],
  ['sign_in_places', 'Sign-ins of the last 90 days'],
  ['hosted_sites', 'Hosted sites'],
  ['sites_visited', 'Sites you visited'],
  ['audit_events', 'Audit log entries about you'],
]

/** A retention period in words, such as "2555 days" or "25 months". */
export function periodText(p: Pick<RetentionPeriod, 'value' | 'unit'>): string {
  const unit = p.value === 1 ? p.unit.replace(/s$/, '') : p.unit
  return `${p.value.toLocaleString('en-GB')} ${unit}`
}

/** A purge report's counts in words, biggest first, such as "12 platform logs, 3 notifications". */
export function purgeSummary(report: Record<string, unknown>): string {
  const counts = (report.counts ?? {}) as Record<string, number>
  const parts = Object.entries(counts)
    .filter(([, n]) => n > 0)
    .sort((a, b) => b[1] - a[1])
    .map(([kind, n]) => `${n.toLocaleString('en-GB')} ${kind.replaceAll('_', ' ')}`)
  return parts.length ? parts.join(', ') : 'Nothing was due'
}

/** Where an erasure stands, in words. */
export function erasureText(e: Erasure): string {
  if (e.finished_at) return `Erased ${new Date(e.finished_at).toLocaleString('en-GB', { timeZone: timeZone() })}`
  if (e.igloos_left > 0) return `Deleting ${e.igloos_left} igloo${e.igloos_left === 1 ? '' : 's'}; Iglu finishes on its own within minutes`
  return 'Finishing'
}
