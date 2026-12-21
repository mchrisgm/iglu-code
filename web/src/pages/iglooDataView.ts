import type { components } from '../api/schema'

export type Attachment = components['schemas']['IglooDataAttachment']
export type MySource = components['schemas']['MyDataSource']
type Mode = Attachment['mode']

/** A source the owner can attach now, with the modes they may choose, widest first. */
export type Attachable = { slug: string; name: string; modes: Mode[] }

/**
 * The sources a rule lets the owner attach without asking, or a grant in
 * force covers, leaving out those already on the igloo. The server checks
 * the igloo's conditions again when it attaches (spec §8.3).
 */
export function attachable(sources: MySource[], attached: string[]): Attachable[] {
  return sources.flatMap((s) => {
    if (attached.includes(s.slug)) return []
    const modes = new Set<Mode>(s.options.filter((o) => o.requires_approval === 'none').map((o) => o.mode))
    if (s.grant) modes.add(s.grant.mode)
    if (modes.size === 0) return []
    return [{ slug: s.slug, name: s.name, modes: (['read_write', 'read'] as Mode[]).filter((m) => modes.has(m)) }]
  })
}

export const modeText = (m: Mode) => (m === 'read' ? 'Read' : 'Read and write')

const day = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium' }).format

/** Where an attachment's right to exist comes from (spec §8.3, §8.4). */
export function viaText(a: Attachment, date: (d: Date) => string = day): string {
  const until = a.expires_at ? `, until ${date(new Date(a.expires_at))}` : ''
  if (a.via === 'request') return `Approved request${until}`
  if (a.via === 'owner_grant') return `Granted by an owner${until}`
  return a.rule ? `From ${a.rule.policy}` : 'From a policy'
}

export const statusLabel: Record<Attachment['status'], string> = {
  attached: 'Attached',
  outside_hours: 'Outside hours',
  blocked: 'Blocked',
  expired: 'Expired',
  error: 'Error',
}

export const statusTone = (s: Attachment['status']) => (s === 'attached' ? 'running' : s === 'outside_hours' ? 'neutral' : 'danger')
