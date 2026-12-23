import type { components } from '../api/schema'
import { dateFormat, fromWall } from '../time'

export type CommandEvent = components['schemas']['CommandEvent']
export type CommandExportRequest = components['schemas']['CommandExportRequest']
export type DesktopRecording = components['schemas']['DesktopRecording']

/** What Iglu records: commands typed in terminals, and what a Windows igloo's desktop shows. */
export type Recorded = 'commands' | 'desktops'

/** What a command auditor chose to read. Times are what the date fields hold, on the firm's clock. */
export type CommandQuery = { what: Recorded; user: string; igloo: string; from: string; to: string; reason: string }

/** What still has to be filled in before Iglu can read, by field. */
export function commandErrors(q: CommandQuery): Partial<Record<'user' | 'from' | 'to' | 'reason', string>> {
  const errors: ReturnType<typeof commandErrors> = {}
  if (!q.user && !q.igloo) errors.user = 'Choose a person, an igloo or both'
  const from = fromWall(q.from)
  if (!from) errors.from = 'Enter a date and time to start from'
  const to = q.to && fromWall(q.to)
  if (q.to && !to) errors.to = 'Enter a date and time, or leave it empty for now'
  else if (from && to && to <= from) errors.to = 'Choose a time after the start'
  const length = [...q.reason.trim()].length
  if (length < 10 || length > 500) errors.reason = 'Say why in 10 to 500 characters'
  return errors
}

/** The address of a page of commands or of recordings. The reason is not in it: it travels in a header, out of logs and history. */
export function commandPath(q: CommandQuery, before?: string): string {
  const params = new URLSearchParams({ from: fromWall(q.from) ?? '' })
  if (q.to) params.set('to', fromWall(q.to) ?? '')
  if (q.user) params.set('user', q.user)
  if (q.igloo) params.set('igloo', q.igloo)
  if (before) params.set('before', before)
  return `/api/admin/command-audit${q.what === 'desktops' ? '/desktops' : ''}?${params}`
}

export const reasonHeader = (reason: string) => ({ 'Iglu-Read-Reason': encodeURIComponent(reason.trim()) })

/** A place in a recording, as "4:05" or "1:02:05". */
export function clock(ms: number): string {
  const s = Math.max(0, Math.floor(ms / 1000))
  const two = (n: number) => String(n).padStart(2, '0')
  const [h, m] = [Math.floor(s / 3600), Math.floor(s / 60) % 60]
  return h ? `${h}:${two(m)}:${two(s % 60)}` : `${m}:${two(s % 60)}`
}

/** "/dev/pts/0" as "pts/0": the part that tells one terminal from another. */
export const terminalName = (tty: string) => tty.replace(/^\/dev\//, '')

const day = dateFormat({ dateStyle: 'medium', timeStyle: 'short' })

/** Where an officer's request stands, for them and for the command auditors. */
export function requestState(r: CommandExportRequest): { tone: 'running' | 'success' | 'neutral' | 'danger'; word: string; text: string } {
  const by = r.decided_by_name ?? 'A command auditor'
  const on = r.decided_at ? ` on ${day(r.decided_at)}` : ''
  switch (r.status) {
    case 'waiting':
      return { tone: 'running', word: 'Waiting', text: `Asked on ${day(r.created_at)}` }
    case 'approved':
      return { tone: 'success', word: 'Agreed', text: `${by} agreed${on}. Good for one export until ${day(r.valid_until!)}` }
    case 'declined':
      return { tone: 'danger', word: 'Declined', text: `${by} declined${on}` }
    case 'used':
      return { tone: 'neutral', word: 'Exported', text: `${by} agreed${on}, and an export has held the commands since` }
    case 'expired':
      return { tone: 'neutral', word: 'Expired', text: `${by} agreed${on}, and no export was made in time` }
  }
}
