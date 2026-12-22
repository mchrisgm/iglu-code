import type { components } from '../api/schema'
import { verifyText } from './iglooView'

export type CoverageIgloo = components['schemas']['BackupCoverageIgloo']
export type Coverage = { storage: string; igloos: CoverageIgloo[]; total_bytes: number; unreachable_nodes: string[] }

export const gbText = (bytes: number) => `${Number((bytes / 2 ** 30).toFixed(1))} GB`

/** How many igloos have no backup in the last 48 hours, in words. */
export function coverageText(igloos: CoverageIgloo[]): string {
  const missing = igloos.filter((i) => i.missing).length
  if (!missing) return `All ${igloos.length} have a backup from the last 48 hours.`
  return `${missing} of ${igloos.length} ${missing === 1 ? 'has' : 'have'} no backup from the last 48 hours.`
}

/** Whether backups are asked for and not one is listed, though every node answered: Proxmox leaves out what its token may not see. */
export const noneListed = ({ igloos, unreachable_nodes }: Coverage) =>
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
