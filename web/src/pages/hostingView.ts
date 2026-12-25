import type { components } from '../api/schema'
import { dateFormat, dayOf, fromWall } from '../time'

export type Site = components['schemas']['Site']
export type SiteDraft = components['schemas']['SiteDraft']
export type SiteDetail = components['schemas']['SiteDetail']
export type HostingLimits = components['schemas']['HostingLimits']
export type DetectedPort = components['schemas']['DetectedPort']
export type AdminSite = components['schemas']['AdminSite']
export type HeldSiteName = components['schemas']['HeldSiteName']
export type SiteNameCheck = components['schemas']['SiteNameCheck']
export type Candidate = components['schemas']['AudienceCandidate']

type Tone = 'running' | 'neutral' | 'info' | 'danger'

/** A site's state as people say it (spec §24.6), with the badge tone that goes with it. */
const states: Record<string, { label: string; tone: Tone }> = {
  live: { label: 'Live', tone: 'running' },
  starting: { label: 'Starting', tone: 'info' },
  down: { label: 'Down', tone: 'danger' },
  asleep: { label: 'Asleep', tone: 'neutral' },
  waking: { label: 'Waking', tone: 'info' },
  paused: { label: 'Paused', tone: 'neutral' },
  expired: { label: 'Expired', tone: 'neutral' },
  revoked: { label: 'Revoked', tone: 'neutral' },
  suspended: { label: 'Suspended', tone: 'danger' },
}

export const stateOf = (state: string) => states[state] ?? { label: state, tone: 'neutral' as Tone }

/** The exposures, least open first (spec §24.3). */
export const exposures = ['private', 'iglu_users', 'firm'] as const

export const exposureNames: Record<string, string> = { private: 'Only me', iglu_users: 'Chosen Iglu users', firm: 'Everyone at the firm' }

export const typeNames: Record<string, string> = { live_port: 'Live port', static_live: 'Live folder', static_snapshot: 'Published snapshot' }

/** The exposures the limits allow, least open first. */
export const allowedExposures = (l: HostingLimits) => exposures.slice(0, exposures.indexOf(l.max_exposure as (typeof exposures)[number]) + 1)

/** A name suggested for a detected server: its process, made into a valid name, or app-<port>. */
export function suggestName(p: Pick<DetectedPort, 'process' | 'port'>): string {
  const words = p.process
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '')
    .slice(0, 30)
  return words.length >= 3 ? `${words}-${p.port}` : `app-${p.port}`
}

/** What keeping the igloo awake does under its limits. Always-on needs a team budget (spec §24.5). */
export const keptAwakeNote = (limits: { keep_awake: string }) =>
  limits.keep_awake === 'always_on'
    ? "The igloo skips its idle stop, shared or not, until your team's budget is used up."
    : 'While the site is shared, the igloo skips its idle stop.'

/** The sites that keep their igloo awake, which finishing work puts to sleep (spec §24.6). */
export const keptAwake = (sites: Site[]) => sites.filter((s) => s.keep_awake).map((s) => s.name)

/** A command line split into words: spaces separate them, and quotes keep a word with spaces whole. */
export function words(line: string): string[] {
  const out: string[] = []
  const re = /"([^"]*)"|'([^']*)'|(\S+)/g
  for (const m of line.matchAll(re)) out.push(m[1] ?? m[2] ?? m[3])
  return out
}

/** Words back into a line the owner can edit, quoting the ones with spaces. */
export const line = (argv: string[] = []) => argv.map((w) => (/\s/.test(w) || w === '' ? `"${w}"` : w)).join(' ')

/** The form's fields, as text, for the host dialog. */
export type Form = {
  name: string
  type: string
  port: string
  folder: string
  command: string
  workdir: string
  env: string
  exposure: string
  users: string[]
  groups: string[]
  expires: string
  keepAwake: boolean
  wakeOnRequest: boolean
  healthPath: string
  passIdentity: boolean
  allowEmbed: boolean
  csp: string[]
  indexFile: string
  spaFallback: boolean
  collaborators: boolean
}

/** The work folder (spec §23.3), as Iglu names it in every igloo; in Windows it is C:\Users\iglu\work. */
const work = '/home/dev/work'

/** A path inside the work folder, as people type it. */
export const inWork = (path: string) => (path === work ? '.' : path.startsWith(`${work}/`) ? path.slice(work.length + 1) : path)

/** A folder, as people read it. */
export const folderText = (path: string) => path.replace('/home/dev/', '')

/** An empty form for a new site of type, or one filled from an existing site. */
export function formOf(l: HostingLimits, start: Partial<Form> = {}, site?: Site): Form {
  if (site) {
    return {
      name: site.name,
      type: site.type,
      port: site.port ? String(site.port) : '',
      folder: inWork(site.folder ?? ''),
      command: line(site.process?.argv),
      workdir: inWork(site.process?.workdir ?? ''),
      env: Object.entries(site.process?.env ?? {})
        .map(([k, v]) => `${k}=${v}`)
        .join('\n'),
      exposure: site.exposure,
      users: site.audience.users,
      groups: site.audience.groups,
      expires: site.expires_at ? site.expires_at.slice(0, 10) : '',
      keepAwake: site.keep_awake,
      wakeOnRequest: site.wake_on_request,
      healthPath: site.health_path,
      passIdentity: site.pass_identity,
      allowEmbed: site.allow_embed,
      // A source an admin has since removed is dropped, or every save would be refused.
      csp: (site.csp_sources ?? []).filter((s) => l.csp_sources.includes(s)),
      indexFile: site.index_file ?? 'index.html',
      spaFallback: site.spa_fallback ?? true,
      collaborators: !!site.include_collaborators,
    }
  }
  return {
    name: '',
    type: l.types[0] ?? 'live_port',
    port: '',
    folder: '',
    command: '',
    workdir: '',
    env: '',
    exposure: l.default_exposure,
    users: [],
    groups: [],
    expires: '',
    keepAwake: false,
    wakeOnRequest: false,
    healthPath: '/',
    passIdentity: false,
    allowEmbed: false,
    csp: [],
    indexFile: 'index.html',
    spaFallback: true,
    collaborators: false,
    ...start,
  }
}

/** NAME=value lines as environment variables. A line without = is a name with an empty value. */
export function envOf(text: string): Record<string, string> | undefined {
  const lines = text.split('\n').filter((l) => l.trim() !== '')
  if (lines.length === 0) return undefined
  return Object.fromEntries(
    lines.map((l) => {
      const at = l.indexOf('=')
      return at < 0 ? [l.trim(), ''] : [l.slice(0, at).trim(), l.slice(at + 1)]
    }),
  )
}

/** The draft the API takes for a form. An end date is the end of that day where the owner is. */
export function draftOf(f: Form): SiteDraft {
  const argv = words(f.command)
  return {
    name: f.name.trim(),
    type: f.type,
    port: f.type === 'live_port' ? Number(f.port) : undefined,
    folder: f.type === 'live_port' ? undefined : f.folder.trim(),
    process: f.type === 'live_port' && argv.length > 0 ? { argv, workdir: f.workdir.trim() || undefined, env: envOf(f.env) } : undefined,
    exposure: f.exposure,
    audience: f.exposure === 'iglu_users' ? { users: f.users, groups: f.groups } : { users: [], groups: [] },
    expires_at: fromWall(`${f.expires}T23:59:00`),
    keep_awake: f.type !== 'static_snapshot' && f.keepAwake,
    wake_on_request: f.type !== 'static_snapshot' && f.wakeOnRequest,
    health_path: f.healthPath || '/',
    pass_identity: f.passIdentity,
    include_collaborators: f.exposure === 'private' && f.collaborators,
    allow_embed: f.allowEmbed,
    csp_sources: f.type === 'live_port' ? [] : f.csp,
    index_file: f.type === 'live_port' ? undefined : f.indexFile.trim() || undefined,
    spa_fallback: f.type === 'live_port' ? undefined : f.spaFallback,
  }
}

const day = dateFormat({ day: 'numeric', month: 'short' }).format

/** Who can open a site, in plain words (spec §24.6): "Who can open this: … Until 16 Jan. Same rules as this igloo." */
export function summary(f: Form, groupNames: string[]): string {
  let who
  if (f.exposure === 'firm') who = 'anyone at the firm who signs in, on the firm network'
  else if (f.exposure === 'iglu_users') {
    const parts = [...(groupNames.length > 0 ? [`members of ${groupNames.join(', ')}`] : []), ...(f.users.length > 0 ? [f.users.length === 1 ? '1 person' : `${f.users.length} people`] : [])]
    who = parts.length > 0 ? `${parts.join(' and ')}, on the firm network` : 'nobody yet: choose people or groups'
  } else who = f.collaborators ? 'you and the project’s collaborators' : 'only you'
  const end = fromWall(`${f.expires}T23:59:00`)
  const until = end ? ` Until ${day(end)}.` : ''
  return `Who can open this: ${who}.${until} Same rules as this igloo.`
}

/**
 * The latest end day the limits allow for exposure, as a date input's value, or '' for no end. An end day means
 * its last minute, so the day before the limit's: that day ends within it.
 */
export function latestEnd(l: HostingLimits, exposure: string, now = new Date()): string {
  const days = l.max_days[exposure] ?? 0
  if (days <= 0) return ''
  return dayOf(new Date(now.getTime() + (days - 1) * 86_400_000))
}

/** Bytes as people read them. */
export function size(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / 1024 / 1024).toFixed(1)} MB`
}

/** What changed in a version, in words. */
export function changeText(v: components['schemas']['SiteVersion']): string {
  const parts = [v.added ? `${v.added} added` : '', v.changed ? `${v.changed} changed` : '', v.removed ? `${v.removed} removed` : ''].filter(Boolean)
  return parts.length > 0 ? parts.join(', ') : 'No changes'
}

/** A 24-hour sparkline's points, oldest first, one per hour ending at now, missing hours as 0. */
export function hourly(hours: SiteDetail['hours'], key: 'requests' | 'errors', now = new Date()): number[] {
  const end = Math.floor(now.getTime() / 3_600_000)
  const by = new Map(hours.map((h) => [Math.floor(new Date(h.hour).getTime() / 3_600_000), h[key]]))
  return Array.from({ length: 24 }, (_, i) => by.get(end - 23 + i) ?? 0)
}

/** A sparkline's SVG path through points, in a width × height box. */
export function sparkPath(points: number[], width: number, height: number): string {
  const max = Math.max(1, ...points)
  const step = points.length > 1 ? width / (points.length - 1) : 0
  return points.map((p, i) => `${i === 0 ? 'M' : 'L'}${(i * step).toFixed(1)},${(height - (p / max) * height).toFixed(1)}`).join(' ')
}

/** What an editor's deep link asks the Hosting tab to open (spec §12.20). */
export type HostingLink = { action: 'host-port'; port: number } | { action: 'rename-site'; site: string }

/** The host dialog a deep link opens, or why it can open none. A port already hosted opens its site. */
export function linkTarget(link: HostingLink, sites: Site[], limits: HostingLimits): { start?: Partial<Form>; site?: Site } | string {
  const site = sites.find((s) => (link.action === 'host-port' ? s.port === link.port : s.name === link.site))
  if (site) return { site }
  if (link.action === 'rename-site') return `This igloo has no site named ${link.site}.`
  if (!limits.types.includes('live_port')) return 'Your policies don’t let you host a running server.'
  if (limits.sites >= limits.max_sites) return 'You have as many sites as you may. Revoke one first.'
  return { start: { type: 'live_port', port: String(link.port), name: suggestName({ port: link.port, process: '' } as DetectedPort) } }
}
