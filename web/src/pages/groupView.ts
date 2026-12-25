import type { Group, GroupImportRow, GroupLink, GroupMember } from '../api/client'
import { expiry } from './assignmentView'

/** A link to a provider's group, in words. */
export const linkName = (link: GroupLink): string => `${linkKind[link.provider]} ${link.name || link.ref}`

const linkKind = { microsoft: 'Entra group', github: 'GitHub team', oidc: 'OpenID Connect group', home: 'Group' } as const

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

/** A group's member number: pending members count, and are said apart (spec §4.2). */
export function memberCount(total: number, pending: number): string {
  const members = total === 1 ? '1 member' : `${total} members`
  return pending > 0 ? `${members} (${pending} not signed in yet)` : members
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
    case 'will_invite':
      return `Will invite ${row.input}: they have not signed in yet, so they join at their first sign-in`
    case 'cannot_invite':
      return `Skipped: ${row.message ?? 'this person cannot be invited'}`
  }
}

/** How many people applying the import adds, invites or gives the new end date. */
export const importAdds = (rows: GroupImportRow[]): number => rows.filter((r) => r.status === 'ok' || r.status === 'already_member' || r.status === 'will_invite').length

/** What adding people did, in words. */
export function addedText(added: number, invited: number): string {
  const out: string[] = []
  if (added > 0 || invited === 0) out.push(added === 1 ? 'Added 1 person.' : `Added ${added} people.`)
  if (invited > 0) out.push(`Invited ${invited === 1 ? '1 person, who joins' : `${invited} people, who join`} at their first sign-in.`)
  return out.join(' ')
}

/** An override of an information barrier needs a reason of 10 to 500 characters (spec §5.9). */
export function reasonOK(reason: string): boolean {
  const n = [...reason.trim()].length
  return n >= 10 && n <= 500
}
