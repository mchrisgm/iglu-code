import type { Group, GroupImportRow, GroupLink, GroupMember } from '../api/client'
import { expiry } from './assignmentView'

/** A link to a provider's group, in words. */
export const linkName = (link: GroupLink): string =>
  `${link.provider === 'microsoft' ? 'Entra group' : 'GitHub team'} ${link.name || link.ref}`

/** Every way a person is in a group (spec §5.1: direct, via an external link, or inherited from a group below). */
export function memberSources(m: GroupMember, now: Date): string[] {
  const out: string[] = []
  if (m.direct) {
    const by = m.added_by ? `Added by ${m.added_by}` : 'Added by hand'
    if (m.expires_at) {
      const ends = expiry(m.expires_at, now).text
      out.push(`${by}, ${ends.charAt(0).toLowerCase()}${ends.slice(1)}`)
    } else out.push(by)
  }
  for (const link of m.via) out.push(`Through ${linkName(link)}`)
  for (const g of m.inherited) out.push(`In ${g.name}, below this group`)
  return out
}

/** Whether a group matches what was typed in the search: part of its name or cost centre. */
export function groupMatches(g: Group, typed: string): boolean {
  const q = typed.trim().toLowerCase()
  return q === '' || g.name.toLowerCase().includes(q) || g.cost_centre.toLowerCase().includes(q)
}

/** What an import does with one entry, in words. */
export function importOutcome(row: GroupImportRow): string {
  const name = row.user?.name ?? row.input
  switch (row.status) {
    case 'ok':
      return `Will add ${name}`
    case 'already_member':
      return `${name} is a member already; gets the new end date`
    case 'duplicate':
      return `Skipped: ${name} is named earlier in the list`
    case 'not_found':
      return 'Skipped: nobody who has signed in to Iglu matches'
    case 'ambiguous':
      return 'Skipped: matches more than one person'
  }
}

/** How many people applying the import adds or gives the new end date. */
export const importAdds = (rows: GroupImportRow[]): number => rows.filter((r) => r.status === 'ok' || r.status === 'already_member').length
