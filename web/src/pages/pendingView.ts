import type { AssignmentScope, PendingImportRow, PendingUser } from '../api/client'
import { costCentres } from './assignmentView'

/** A YYYY-MM-DD date as people read it, without a time zone shifting the day. */
export function dayText(date: string): string {
  return new Date(`${date}T00:00:00Z`).toLocaleDateString(undefined, { dateStyle: 'medium', timeZone: 'UTC' })
}

/** The badge on an invitation open 60 days or more (spec §4.2). */
export const flaggedText = 'Not signed in after 60 days'

/** What the directory said about an invitation, as a badge (spec §4.2). */
export function directoryBadge(p: Pick<PendingUser, 'lookup' | 'display_name' | 'department'>): { tone: 'success' | 'running' | 'danger'; text: string } {
  switch (p.lookup) {
    case 'found':
      return { tone: 'success', text: `Found in directory: ${[p.display_name, p.department].filter(Boolean).join(', ')}` }
    case 'failed':
      return { tone: 'danger', text: 'Lookup failed, tried again daily' }
    default:
      return { tone: 'running', text: 'Not found yet' }
  }
}

/** A row of an invitation import: conflicting, or what the directory said (spec §4.2). */
export function importBadge(row: Pick<PendingImportRow, 'status' | 'lookup' | 'display_name' | 'department'>): ReturnType<typeof directoryBadge> {
  if (row.status === 'error') return { tone: 'danger', text: 'Conflict' }
  return directoryBadge({ lookup: (row.lookup ?? '') as PendingUser['lookup'], display_name: row.display_name ?? '', department: row.department ?? '' })
}

export const statusText: Record<PendingUser['status'], string> = {
  pending: 'Not signed in yet',
  claimed: 'Signed in',
  expired: 'Expired',
  revoked: 'Revoked',
}

/**
 * The ready-to-paste note for a person invited before their first sign-in
 * (spec §4.2): where Iglu is, how to sign in, and the welcome note.
 */
export function inviteMessage(p: Pick<PendingUser, 'email' | 'github_login' | 'welcome_note' | 'active_from'>, address: string): string {
  const lines = ['Hello,', '', `You have been set up on Iglu, the firm's development environment: ${address}`, '']
  lines.push(p.github_login ? `Sign in with GitHub as ${p.github_login}.` : `Sign in with your firm Microsoft account, ${p.email}.`)
  if (p.active_from) lines.push(`Your access starts on ${dayText(p.active_from)}.`)
  if (p.welcome_note) lines.push('', p.welcome_note)
  return lines.join('\n')
}

/** An invitation form's fields, as text. */
export type InviteDraft = {
  email: string
  githubLogin: string
  persona: string
  welcomeNote: string
  note: string
  activeFrom: string
  expiresOn: string
  /** Each ticked group with its membership's end, kept as stored until changed. */
  groups: { group_id: string; expires_at?: string }[]
  /** Each ticked role with its scope, and the cost centres as typed. */
  roles: { role_id: string; scope: AssignmentScope; centres?: string }[]
}

export function inviteDraftOf(p?: PendingUser): InviteDraft {
  return {
    email: p?.email ?? '',
    githubLogin: p?.github_login ?? '',
    persona: p?.persona ?? '',
    welcomeNote: p?.welcome_note ?? '',
    note: p?.note ?? '',
    activeFrom: p?.active_from ?? '',
    expiresOn: p?.expires_at ? p.expires_at.slice(0, 10) : '',
    groups: p?.groups.map((g) => ({ group_id: g.group_id, expires_at: g.expires_at })) ?? [],
    roles: p?.roles.map((r) => ({ role_id: r.role_id, scope: r.scope })) ?? [],
  }
}

/** The request body for a draft. */
export function inviteBodyOf(d: InviteDraft) {
  return {
    email: d.email.trim(),
    github_login: d.githubLogin.trim() || undefined,
    persona: d.persona || undefined,
    welcome_note: d.welcomeNote || undefined,
    note: d.note || undefined,
    active_from: d.activeFrom || undefined,
    // The end of the chosen day, UTC: the person keeps access all that day.
    expires_at: d.expiresOn ? `${d.expiresOn}T23:59:59Z` : undefined,
    groups: d.groups.map((g) => ({ group_id: g.group_id, expires_at: g.expires_at })),
    roles: d.roles.map((r) => ({ role_id: r.role_id, scope: r.centres === undefined ? r.scope : { ...r.scope, values: costCentres(r.centres) } })),
  }
}

/** What each persona means, in the words the welcome flow asks with (spec §29.1). */
export const personaText: Record<'developer' | 'analyst' | 'other', string> = {
  developer: 'Develop software',
  analyst: 'Analyse data',
  other: 'Something else',
}

/** Tutorial ids typed as a comma-separated list, trimmed, without blanks or repeats. */
export function tutorialsOf(text: string): string[] {
  return [...new Set(text.split(',').map((t) => t.trim().toLowerCase()).filter(Boolean))]
}

/** An entitlement's value in a few words, for the first-day preview. */
export function briefValue(value: unknown): string {
  if (typeof value === 'boolean') return value ? 'On' : 'Off'
  if (Array.isArray(value)) return value.length === 0 ? 'None' : value.map((v) => (typeof v === 'object' ? JSON.stringify(v) : String(v))).join(', ')
  if (value === null || value === undefined || value === '') return 'Not set'
  return typeof value === 'object' ? JSON.stringify(value) : String(value)
}
