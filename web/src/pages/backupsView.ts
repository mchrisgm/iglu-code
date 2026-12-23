import type { components } from '../api/schema'
import { verifyText } from './iglooView'

export type CoverageIgloo = components['schemas']['BackupCoverageIgloo']
export type Drill = components['schemas']['RestoreDrill']
export type Targets = components['schemas']['DrTargets']
export type Coverage = {
  storage: string
  igloos: CoverageIgloo[]
  total_bytes: number
  unreachable_nodes: string[]
  verified_at?: string
  drills: Drill[]
  targets: Targets
}

export const gbText = (bytes: number) => `${Number((bytes / 2 ** 30).toFixed(1))} GB`

/** How many igloos have no backup in the last 48 hours, in words. */
export function coverageText(igloos: CoverageIgloo[]): string {
  const missing = igloos.filter((i) => i.missing).length
  if (!missing) return `All ${igloos.length} have a backup from the last 48 hours.`
  return `${missing} of ${igloos.length} ${missing === 1 ? 'has' : 'have'} no backup from the last 48 hours.`
}

/** Whether backups are asked for and not one is listed, though every node answered: Proxmox leaves out what its token may not see. */
export const noneListed = ({ igloos, unreachable_nodes }: Pick<Coverage, 'igloos' | 'unreachable_nodes'>) =>
  unreachable_nodes.length === 0 && igloos.some((i) => i.schedule !== 'off') && igloos.every((i) => i.backups === 0)

/** Those without a recent backup first, then by name as the server sent them. */
export const missingFirst = (igloos: CoverageIgloo[]) => [...igloos].sort((a, b) => Number(b.missing) - Number(a.missing))

/** The facts under an igloo's name. */
export function coverageFacts(i: CoverageIgloo, when: (iso: string) => string): string[] {
  return [
    i.newest_at ? `Newest ${when(i.newest_at)}` : 'No backup',
    `${i.backups} kept, ${gbText(i.size_bytes)}`,
    i.schedule === 'off' ? 'Backups off in policy' : `Backed up ${i.schedule}`,
    verifyText(i.verification),
  ].filter(Boolean)
}

const some = (n: number, unit: string) => `${n} ${unit}${n === 1 ? '' : 's'}`

/** How long something took or lasts, in the largest unit that still says enough. */
export function spanText(seconds: number): string {
  if (seconds < 60) return 'under a minute'
  if (seconds < 90 * 60) return some(Math.round(seconds / 60), 'minute')
  if (seconds < 48 * 3600) return some(Math.round(seconds / 3600), 'hour')
  return some(Math.round(seconds / 86_400), 'day')
}

/** The two recovery targets, what is measured against each, and whether it is met (spec §15.3). */
export function targetRows(t: Targets): { name: string; target: string; measured: string; badge: string; tone: 'success' | 'danger' | 'neutral' }[] {
  const row = (name: string, target: string, measured: string | undefined, none: string, missed: boolean) => ({
    name,
    target,
    measured: measured ?? none,
    badge: missed ? 'Target missed' : measured ? 'Target met' : 'Not measured',
    tone: missed ? ('danger' as const) : measured ? ('success' as const) : ('neutral' as const),
  })
  return [
    row(
      'Recovery point',
      `At most ${some(t.rpo_hours, 'hour')} of work lost`,
      t.backup_age_seconds === undefined ? undefined : `Longest without a new backup: ${spanText(t.backup_age_seconds)}`,
      'No igloo should have backups',
      t.rpo_missed,
    ),
    row(
      'Recovery time',
      `Working again within ${some(t.rto_hours, 'hour')}`,
      t.restore_seconds === undefined ? undefined : `Slowest restore in the last drill: ${spanText(t.restore_seconds)}`,
      'Measured by the next restore drill that passes',
      t.rto_missed,
    ),
  ]
}

const drillResults = {
  running: { label: 'Running', tone: 'running' },
  passed: { label: 'Passed', tone: 'success' },
  failed: { label: 'Failed', tone: 'danger' },
} as const

export const drillResult = (r: Drill['result']) => drillResults[r]

/** What a drill did, in one line. */
export function drillText(d: Drill): string {
  if (d.detail) return d.detail
  const passed = d.samples.filter((s) => s.result === 'passed').length
  if (d.result === 'running') return d.samples.length === 0 ? 'It begins within a minute.' : `${some(passed, 'backup')} restored and read so far.`
  return `${passed} of ${some(d.samples.length, 'backup')} came back and could be read.`
}

export const drillAsker = (d: Drill) => (d.scheduled ? 'On schedule' : d.requested_by_name ? `Asked for by ${d.requested_by_name}` : 'Asked for by an admin')
