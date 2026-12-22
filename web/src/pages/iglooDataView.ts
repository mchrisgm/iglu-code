import type { components } from '../api/schema'
import { authModeNames, bytesText, typeNames } from './dataSourceView'
import { dateFormat } from '../time'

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

const day = dateFormat({ dateStyle: 'medium' }).format

type Ask = { mode: Mode; justification: string; days: number; folders: string; igloos: string[] }

/** The body of an access request (spec §8.4); only a drive has narrower paths, one per line. */
export function askBody(s: MySource, { folders, justification, ...ask }: Ask) {
  const subpaths = folders.split('\n').map((l) => l.trim()).filter(Boolean)
  return { source: s.slug, ...ask, justification: justification.trim(), ...(kindOf(s.type) === 'Drives' && subpaths.length ? { subpaths } : {}) }
}

/**
 * Whether Iglu enforces a combination's access or the source's own permissions
 * decide it (spec §8.6); null where write access leaves nothing to enforce.
 */
export function modeStrength(type: MySource['type'], auth: Attachment['auth_mode'], mode: Mode): string | null {
  const enforced = kindOf(type) === 'Drives' || kindOf(type) === 'Storage' || auth === 'service'
  if (!enforced) return 'Advisory: your own permissions in the source decide what you can do.'
  return mode === 'read' ? 'Read only is enforced.' : null
}

/** The facts a dialog card shows under a source's name (spec §8.4). */
export function cardFacts(s: MySource, option?: Option): string[] {
  const auth = option?.auth_mode ?? s.grant?.auth_mode ?? s.options[0]?.auth_mode
  return [
    typeNames[s.type],
    s.classification,
    ...(s.owners.length ? [`Owners: ${s.owners.map((o) => o.name).join(', ')}`] : []),
    ...(auth ? [authModeNames[auth]] : []),
  ]
}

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

type Option = MySource['options'][number]
type Conditions = Option['conditions'][number]

/** The four headings the dialog groups sources under (spec §8.6). */
export function kindOf(type: MySource['type']): 'Drives' | 'Databases' | 'Storage' | 'APIs' {
  if (type === 'smb' || type === 'nfs') return 'Drives'
  if (type === 'azure_blob' || type === 'adls' || type === 's3') return 'Storage'
  if (type === 'http_api') return 'APIs'
  return 'Databases'
}

/** The modes a person may ask for: approval needed, no grant in force and nothing asked yet. */
export function askable(s: MySource): Mode[] {
  if (s.grant || s.pending_request) return []
  const modes = new Set(s.options.filter((o) => o.requires_approval !== 'none').map((o) => o.mode))
  return (['read_write', 'read'] as Mode[]).filter((m) => modes.has(m))
}

/**
 * The rule a choice stands on (spec §8.3): the widest one for that mode needing
 * no approval whose conditions the igloo meets; if none does, the widest.
 */
export function optionFor(s: MySource, mode: Mode, meets: (o: Option) => boolean = () => true): Option | undefined {
  const free = s.options.filter((o) => o.mode === mode && o.requires_approval === 'none')
  return free.find(meets) ?? free[0]
}

/** Which rule applies, then each restriction it carries. A temporary grant has no version. */
export function ruleLines(o: Option): string[] {
  const from = [o.rule.group && `group ${o.rule.group}`, o.rule.version > 0 && `version ${o.rule.version}`].filter(Boolean).join(', ')
  return [`From ${o.rule.policy}${from ? ` (${from})` : ''}`, ...o.applied]
}

/** One condition an igloo does not meet yet, and the setting that would meet it, if one does. */
export type Unmet = { text: string; fix?: { key: string; value: unknown; label: string } }

const downloads = ['off', 'approval', 'on']
const networks = ['none', 'allowlist', 'open']

/**
 * What a new igloo's choices leave unmet of a rule's conditions (spec §8.3),
 * worked out as the server does for the three settings the dialog sets;
 * the rest are said in words. The server checks them all again on Create.
 */
export function unmetBy(conditions: Conditions[], template: string, settings: Record<string, unknown>): Unmet[] {
  const out: Unmet[] = []
  for (const c of conditions) {
    if (c.templates?.length && !c.templates.includes(template)) out.push({ text: `Needs the ${c.templates.join(' or ')} template.` })
    const net = String(settings['network.network_mode'] ?? 'none')
    if (c.network_modes?.length && !c.network_modes.includes(net as never)) {
      const to = networks.find((n) => c.network_modes?.includes(n as never)) ?? 'none'
      out.push({ text: `Needs network access: ${c.network_modes.join(' or ')}.`, fix: { key: 'network.network_mode', value: to, label: `Use ${to}` } })
    }
    const dl = String(settings['features.file_download'] ?? 'off')
    if (c.max_file_download && downloads.indexOf(dl) > downloads.indexOf(c.max_file_download)) {
      out.push({ text: `File download must be ${c.max_file_download} or stricter.`, fix: { key: 'features.file_download', value: c.max_file_download, label: `Set download to ${c.max_file_download}` } })
    }
    if (c.require_command_audit && settings['audit.command_audit'] !== 'commands') {
      out.push({ text: 'Needs command audit on.', fix: { key: 'audit.command_audit', value: 'commands', label: 'Turn on command audit' } })
    }
  }
  return out
}

/** The conditions the dialog can't settle, said as facts to know before attaching. */
export function notesOf(conditions: Conditions[]): string[] {
  return conditions.flatMap((c) => [
    ...(c.hours ? [`Usable only ${c.hours}.`] : []),
    ...(c.max_attached_igloos ? [`On at most ${c.max_attached_igloos} of your igloos at once.`] : []),
  ])
}

export type GateTutorial = components['schemas']['GateTutorial']

/** The tutorials still to pass before an option opens (spec §29.3), with their titles. */
export function lockedBy(conditions: Conditions[], tutorials: GateTutorial[]): GateTutorial[] {
  const ids = [...new Set(conditions.flatMap((c) => c.require_tutorials ?? []))]
  return ids.map((id) => tutorials.find((t) => t.id === id) ?? { id, title: id, passed: false }).filter((t) => !t.passed)
}

export type RequestContext = components['schemas']['DataRequestContext']

const conditionWords = (c: Conditions): string[] => [
  ...(c.templates?.length ? [`the ${c.templates.join(' or ')} template`] : []),
  ...(c.network_modes?.length ? [`network access ${c.network_modes.join(' or ')}`] : []),
  ...(c.max_file_download ? [`file download ${c.max_file_download} or stricter`] : []),
  ...(c.require_command_audit ? ['command audit on'] : []),
  ...(c.hours ? [`only ${c.hours}`] : []),
  ...(c.max_attached_igloos ? [`at most ${c.max_attached_igloos} of their igloos`] : []),
  ...(c.max_site_exposure ? [`sites shared no wider than ${c.max_site_exposure}`] : []),
  ...(c.require_tutorials?.length ? [`tutorials passed: ${c.require_tutorials.join(', ')}`] : []),
]

/** What an approver weighs a data request by (spec §8.4). */
export function contextLines({ groups, igloos, conditions }: RequestContext): string[] {
  const applies = [...new Set(conditions.flatMap(conditionWords))]
  return [
    `Their groups: ${groups.join(', ') || 'none'}.`,
    ...igloos.map((i) => `Igloo ${i.name}: network access ${i.network_mode}, file download ${i.file_download}, command audit ${i.command_audit ? 'on' : 'off'}.`),
    `Will apply: ${applies.join('; ') || 'no conditions'}.`,
  ]
}

/** datasources.DrivePending, as the server words it. */
const drivePending = 'It appears in /mnt/drives when the igloo next starts.'

/** Whether a drive on a running igloo only appears after a restart (spec §8.4). */
export function waitsForRestart(a: Attachment, sources: MySource[], justAttached: string): boolean {
  if (a.reason === drivePending) return true
  return a.source === justAttached && a.status === 'attached' && sources.some((s) => s.slug === a.source && kindOf(s.type) === 'Drives')
}

/** Where a drive is inside the igloo, and its free space (spec §8.4). */
export function mountLine(a: Attachment): string {
  if (a.type !== 'smb' && a.type !== 'nfs') return ''
  const path = `/mnt/drives/${a.source}`
  return a.free_bytes === undefined ? path : `${path} · ${a.free_bytes === 0 ? 'full' : `${bytesText(a.free_bytes)} free`}`
}

export type DataTest = components['schemas']['IglooDataTest']

/** What Test from the igloo found, in words (spec §8.4). */
export function testLine(t: DataTest): string {
  return t.ok ? `Works: ${t.check} in ${t.latency_ms} ms.` : `Failed: ${t.detail}`
}
