import type { components } from '../api/schema'
import { appName } from './iglooView'

export type CollabSession = components['schemas']['CollabSession']
export type CollabGuest = components['schemas']['CollabGuest']
export type CollabRole = components['schemas']['CollabRole']
export type IglooCollab = components['schemas']['IglooCollab']

const names = new Intl.ListFormat('en', { type: 'conjunction' })
export const listed = (all: string[]) => names.format(all)

const some = (n: number, word: string) => `${n} ${word}${n === 1 ? '' : 's'}`

/** A number of minutes as people say it: "1 hour 30 minutes". */
export const lengthText = (minutes: number) =>
  [minutes >= 60 && some(Math.floor(minutes / 60), 'hour'), minutes % 60 > 0 && some(minutes % 60, 'minute')].filter(Boolean).join(' ')

/** The lengths of time to choose from, up to what the policies allow. */
export const lengths = (max: number) => [...new Set([30, 60, 120, 240, 480].filter((n) => n < max).concat(max))]

/** The one chosen to begin with: an hour, or all there is. */
export const usualLength = (max: number) => Math.min(60, max)

export const roleName: Record<CollabRole, string> = { watch: 'Watch', pair: 'Pair' }

/** What a role lets a guest do, for the owner who gives it. A keyboard on a Windows desktop opens a terminal, so without terminals a guest only sees it. */
export const roleHelp = (role: CollabRole, terminals: boolean, windows: boolean) =>
  windows
    ? role === 'pair' && terminals
      ? 'They see your desktop while you have it open, and use its mouse and keyboard with you.'
      : `They see your desktop while you have it open, and touch nothing.${role === 'pair' ? ' Your policies close terminals to guests, and the keyboard of a desktop with them.' : ''}`
    : role === 'watch'
      ? 'They see your files, editors and notebooks, and change nothing.'
      : `They edit your files and notebooks with you${terminals ? ', and can open a terminal of their own' : '. Terminals stay closed to them'}.`

/** Where a guest is, in a badge. */
export function guestBadge(g: CollabGuest): { tone: 'running' | 'neutral' | 'danger'; label: string } {
  if (g.blocked || g.role === 'off') return { tone: 'danger', label: 'Kept out' }
  return g.joined ? { tone: 'running', label: 'Here' } : { tone: 'neutral', label: 'Invited' }
}

/** What a guest may do now, for the owner. */
export function guestText(g: CollabGuest): string {
  if (g.blocked || g.role === 'off') return 'Your policies or an information barrier keep them out now.'
  if (g.role !== g.invited_role) return 'Watch: your policies no longer let guests work in this igloo.'
  return g.role === 'pair' && g.terminal ? 'Pair, with a terminal' : roleName[g.role]
}

export type InviteDraft = { people: { id: string; name: string; outside: boolean }[]; role: CollabRole; minutes: number; reason: string }

/** Whether an invitation waits for a ticket, and so needs a reason (spec §13.5). */
export const waits = (d: InviteDraft, approval: boolean) => approval && d.people.some((p) => p.outside)

/** What is wrong with an invitation, by the field the server names. */
export const problemsOf = (d: InviteDraft, approval: boolean): { user_ids?: string; reason?: string } => ({
  ...(d.people.length === 0 && { user_ids: 'Choose a person.' }),
  ...(waits(d, approval) && !d.reason.trim() && { reason: 'Say why they need to be in this igloo.' }),
})

/** What the owner reads once people are invited. */
export function invitedText(d: InviteDraft, approval: boolean): string {
  const waiting = approval ? d.people.filter((p) => p.outside) : []
  const told = d.people.filter((p) => !waiting.includes(p))
  return [
    told.length > 0 && `Invited ${listed(told.map((p) => p.name))}, who ${told.length === 1 ? 'has' : 'have'} been told.`,
    waiting.length > 0 && `The invitation of ${listed(waiting.map((p) => p.name))} waits for approval, because they are in none of your groups.`,
  ]
    .filter(Boolean)
    .join(' ')
}

/** What a guest may open: the words on the button, and where it goes. */
export const opening = (app: string, x: CollabSession): { text: string; to: string } =>
  app === 'files'
    ? { text: 'Look at the files', to: `/shared/${x.id}` }
    : { text: `Open ${app === 'terminal' ? 'a terminal' : app === 'desktop' ? 'the desktop' : appName(app)}`, to: app === 'desktop' ? `/desktop/${x.igloo_id}` : `/api/igloos/${x.igloo_id}/open?app=${app}` }

/** What someone may do in another person's igloo, for themselves. */
export function yourPart(x: CollabSession): string {
  const { you, owner } = x
  if (!you || you.blocked || you.role === 'off') return `${owner.name}’s policies or an information barrier keep you out of this session now.`
  if (x.apps?.includes('desktop')) return you.role === 'pair' && you.terminal ? `You see ${owner.name}’s desktop, and can use its mouse and keyboard.` : `You see ${owner.name}’s desktop, and can change nothing in it.`
  if (you.role === 'watch') return 'You can look at what is open, and change nothing.'
  return `You can work in the igloo with ${owner.name}${you.terminal ? ', in the editors and in a terminal of your own' : ', in the editors. Terminals are closed to guests'}.`
}
