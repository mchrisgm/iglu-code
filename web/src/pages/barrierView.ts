import type { Barrier, BarrierCrossing, BarrierEvent, BarrierSuspension } from '../api/client'

/** What the barrier editor holds: the body of POST and PATCH without the version. */
export type BarrierDraft = {
  name: string
  description: string
  mode: Barrier['mode']
  owner: string
  enabled: boolean
  side_a: string[]
  side_b: string[]
}

export function draftOf(b: Barrier | undefined, me: { id: string }): BarrierDraft {
  if (!b) return { name: '', description: '', mode: 'crossing_required', owner: me.id, enabled: true, side_a: [], side_b: [] }
  return {
    name: b.name,
    description: b.description,
    mode: b.mode,
    owner: b.owner?.id ?? me.id,
    enabled: b.enabled,
    side_a: b.side_a.map((g) => g.id),
    side_b: b.side_b.map((g) => g.id),
  }
}

/** The problems the server would refuse, by field, so the form can say so before sending. */
export function draftProblems(d: BarrierDraft): Partial<Record<'name' | 'side_a' | 'side_b', string>> {
  const out: Partial<Record<'name' | 'side_a' | 'side_b', string>> = {}
  if (!d.name.trim()) out.name = 'Give the barrier a name.'
  if (d.side_a.length === 0) out.side_a = 'Choose at least one group for this side.'
  if (d.side_b.length === 0) out.side_b = 'Choose at least one group for this side.'
  if (d.side_a.some((g) => d.side_b.includes(g))) out.side_b = 'A group can be on one side only.'
  return out
}

export const modeWords: Record<Barrier['mode'], string> = {
  crossing_required: 'Crossing required',
  block: 'Blocked outright',
}

export const modeHelp: Record<Barrier['mode'], string> = {
  crossing_required: 'People on opposite sides can work together only through a wall crossing compliance approves.',
  block: 'Nobody crosses this barrier, not even with approval.',
}

/** What a crossing opens: "Bob Brown with Pete Park", or "Bob Brown to Pete Park’s site margins". */
export const crossingWords = (c: Pick<BarrierCrossing, 'user' | 'counterpart' | 'resource'>) =>
  c.resource
    ? `${c.user.name} to ${c.counterpart.name}’s ${c.resource.kind} ${c.resource.name || '(gone)'}`
    : `${c.user.name} with ${c.counterpart.name}`

const kindWords: Record<BarrierSuspension['kind'], string> = { site: 'Hosted site', project: 'Project', data_source: 'Data source', igloo: 'Igloo shared or worked in together' }

/** "Hosted site margins of Pete Park". */
export const suspensionTitle = (s: Pick<BarrierSuspension, 'kind' | 'name' | 'owners'>) =>
  `${kindWords[s.kind]} ${s.name}${s.owners.length > 0 ? ` of ${s.owners.join(', ')}` : ''}`

/** The people kept out by name, at most `most` of them. */
export const suspendedPeople = (people: string[], most = 10) =>
  people.length > most ? `${people.slice(0, most).join(', ')} and ${people.length - most} more` : people.join(', ')

type Tone = 'running' | 'info' | 'danger' | 'neutral'

/** A crossing's state as its badge says it. */
export function crossingBadge(c: Pick<BarrierCrossing, 'status'>): { tone: Tone; words: string } {
  switch (c.status) {
    case 'pending':
      return { tone: 'info', words: 'Waiting for approval' }
    case 'approved':
      return { tone: 'running', words: 'Crossing in force' }
    case 'rejected':
      return { tone: 'danger', words: 'Rejected' }
    case 'revoked':
      return { tone: 'neutral', words: 'Revoked' }
    default:
      return { tone: 'neutral', words: 'Ended' }
  }
}

export const purposeWords: Record<BarrierEvent['purpose'], string> = {
  inspect: 'opening an igloo of',
  approve: 'routing a request to',
  find: 'finding',
  membership: 'joining a group with',
  site_view: 'opening a site of',
  site_share: 'sharing a site with',
  share: 'sharing an igloo with',
  share_view: 'opening files shared by',
  collaborate: 'working in one igloo with',
  transfer: 'transferring an igloo from or to',
}

/** "Erin Evans was stopped opening an igloo of Pete Park". */
export const attempt = (e: BarrierEvent) => `${e.actor.name} was stopped ${purposeWords[e.purpose]} ${e.other.name}`

/** The groups on a side by name, joined for a row. */
export const sideNames = (side: Barrier['side_a']) => side.map((g) => g.name).join(', ')

/** Whole days from 1 to 30, as the crossing request allows. */
export function daysProblem(days: string): string | undefined {
  const n = Number(days)
  return Number.isInteger(n) && n >= 1 && n <= 30 ? undefined : 'Choose 1 to 30 days.'
}
