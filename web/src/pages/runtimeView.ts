import type { AvailableRuntime, RuntimeGroupUse, RuntimeRollout, RuntimeStatus, RuntimeVersion } from '../api/client'
import { dayOf, dayText } from '../time'

const names: Record<string, string> = { python: 'Python', node: 'Node.js', java: 'Java (Temurin)', go: 'Go', r: 'R', dotnet: '.NET', rust: 'Rust' }

/** How a language or tool is named on the page; tools keep their own name. */
export const langName = (lang: string) => names[lang] ?? lang

/** One language or tool and its versions, in the order the server lists them. */
export type RuntimeGroup = { lang: string; kind: RuntimeVersion['kind']; versions: RuntimeVersion[] }

export function byLang(versions: RuntimeVersion[]): RuntimeGroup[] {
  const groups = new Map<string, RuntimeGroup>()
  for (const v of versions) {
    const group = groups.get(v.lang)
    if (group) group.versions.push(v)
    else groups.set(v.lang, { lang: v.lang, kind: v.kind, versions: [v] })
  }
  return [...groups.values()]
}

export const statusLabel: Record<RuntimeStatus, string> = { current: 'Current', supported: 'Supported', deprecated: 'Deprecated', blocked: 'Blocked' }
export const statusTone = { current: 'info', supported: 'neutral', deprecated: 'neutral', blocked: 'danger' } as const satisfies Record<RuntimeStatus, string>

type Published = Pick<RuntimeVersion, 'published' | 'artifact_ref' | 'windows'>

/** Whether igloos of some kind are offered the version (while it is current or supported). */
export const isPublished = (v: Published) => v.published || !!v.windows?.published

/** The igloos a published version has an added build for that is not published yet. */
export function waitingFor(v: Published): 'Linux' | 'Windows' | undefined {
  if (v.published) return v.windows && !v.windows.published ? 'Windows' : undefined
  return v.windows?.published && v.artifact_ref ? 'Linux' : undefined
}

/**
 * The status changes an admin can make. An unpublished version can only be
 * published (current or supported) or blocked; a published one can move to
 * any other status, or take its own again to publish a build added since.
 */
export function changesFrom(v: Published & Pick<RuntimeVersion, 'status'>): RuntimeStatus[] {
  const all = ['current', 'supported', 'deprecated', 'blocked'] as const
  if (!isPublished(v)) return all.filter((s) => s !== 'deprecated')
  return all.filter((s) => s !== v.status || (waitingFor(v) && (s === 'current' || s === 'supported')))
}

/** A change's button. */
export function changeLabel(v: Published & Pick<RuntimeVersion, 'status'>, to: RuntimeStatus): string {
  const published = isPublished(v)
  if (published && to === v.status) return `Publish for ${waitingFor(v)}`
  return { current: published ? 'Make current' : 'Publish as current', supported: published ? 'Make supported' : 'Publish as supported', deprecated: 'Deprecate', blocked: 'Block' }[to]
}

type Build = Pick<RuntimeVersion, 'signature_ok' | 'scanned_at' | 'vulnerabilities'> & { system?: 'Linux' | 'Windows' }

/** The version's builds, named by the igloos they are for once there is one for Windows. */
export const buildsOf = (v: RuntimeVersion): Build[] => (v.windows ? [...(v.artifact_ref ? [{ ...v, system: 'Linux' as const }] : []), { ...v.windows, system: 'Windows' }] : [v])

/** An offered build's name: "Python 3.13.1", or "Python 3.13.1 for Windows". */
export const offerName = (a: Pick<AvailableRuntime, 'lang' | 'version' | 'platform'>) => `${langName(a.lang)} ${a.version}${a.platform === 'windows' ? ' for Windows' : ''}`

const dayMs = 24 * 60 * 60 * 1000

/** Days until upstream's end of life (negative once past), or undefined when unknown. */
export function daysToEOL(eol: string | undefined, now: Date): number | undefined {
  if (!eol) return undefined
  const [y, m, d] = eol.split('-').map(Number)
  const today = Date.parse(dayOf(now))
  return Math.round((Date.UTC(y, m - 1, d) - today) / dayMs)
}

/** The spec's 90-day end-of-life warning (§12.22). */
export const eolSoon = (days: number | undefined) => days !== undefined && days <= 90

/** The checksum an offer brings, as the import takes it; R brings none. */
export function offeredChecksum(a: AvailableRuntime): { sha256?: string; sha512?: string } {
  if (a.sha256) return { sha256: a.sha256 }
  if (a.sha512) return { sha512: a.sha512 }
  return {}
}

const hex = /^[0-9a-fA-F]+$/

/** Reads a pasted checksum as the import wants it: 64 hex characters is SHA-256, 128 is SHA-512. */
export function readChecksum(text: string): { sha256: string } | { sha512: string } | undefined {
  const t = text.trim()
  if (!hex.test(t)) return undefined
  if (t.length === 64) return { sha256: t.toLowerCase() }
  if (t.length === 128) return { sha512: t.toLowerCase() }
  return undefined
}

/** Published versions whose end of life is 90 days away or less (or past), soonest first. */
export function endingSoon(versions: RuntimeVersion[], now: Date): (RuntimeVersion & { days: number })[] {
  return versions
    .filter((v) => isPublished(v) && v.status !== 'blocked')
    .flatMap((v) => {
      const days = daysToEOL(v.eol_date, now)
      return eolSoon(days) && days !== undefined ? [{ ...v, days }] : []
    })
    .sort((a, b) => a.days - b.days)
}

/** The report's rows by group, in the order the server sends them. */
export function usageByGroup(rows: RuntimeGroupUse[]): { id: string; name: string; rows: RuntimeGroupUse[] }[] {
  const groups = new Map<string, { id: string; name: string; rows: RuntimeGroupUse[] }>()
  for (const r of rows) {
    const g = groups.get(r.group_id)
    if (g) g.rows.push(r)
    else groups.set(r.group_id, { id: r.group_id, name: r.group_name, rows: [r] })
  }
  return [...groups.values()]
}

/**
 * A version as the new-igloo dialog's Languages picker offers it (spec
 * §12.22): deprecated ones say so with their end-of-life date.
 */
export function pickerLabel(v: { version: string; status: RuntimeStatus; eol_date?: string }, day: (d: Date) => string): string {
  if (v.status !== 'deprecated') return v.version
  if (!v.eol_date) return `${v.version} (deprecated)`
  const [y, m, d] = v.eol_date.split('-').map(Number)
  return `${v.version} (deprecated, support ends ${day(new Date(y, m - 1, d))})`
}

/** The versions to send with Create: languages set to None are left out. */
export const chosenRuntimes = (picked: Record<string, string>) => Object.fromEntries(Object.entries(picked).filter(([, v]) => v))

/** A version's release line, its first two parts: 3.12 for 3.12.8 (as the server's runtimes.Line). */
export const lineOf = (version: string) => version.split(/[.+_-]/).slice(0, 2).join('.')

/** The button for a minor or major upgrade (spec §12.22): "Upgrade Python 3.12 → 3.13". */
export const upgradeLabel = (lang: string, from: string, to: string) => `Upgrade ${langName(lang)} ${lineOf(from)} → ${lineOf(to)}`

/** The warning a deprecated or blocked version carries, with its end of life when known. */
export function versionWarning(status: RuntimeStatus, eol: string | undefined): string | undefined {
  if (status === 'blocked') return 'Blocked: it is switched to an allowed version at a start after the grace period'
  if (status !== 'deprecated') return undefined
  return eol ? `Deprecated, end of life ${dayText(eol)}` : 'Deprecated'
}

/** How far a patch rollout reaches (spec §12.22). */
export const stageLabel = (stage: RuntimeRollout['stage']) => (stage === 100 ? 'All igloos on its line' : `${stage}% of igloos on its line`)

/** Where a rollout stands: running, paused or taken over by a newer patch. */
export function rolloutState(r: Pick<RuntimeRollout, 'paused_reason' | 'completed_at'>): { label: string; tone: 'info' | 'danger' | 'neutral' } {
  if (r.completed_at) return { label: 'Complete', tone: 'neutral' }
  if (r.paused_reason) return { label: 'Paused', tone: 'danger' }
  return { label: 'Rolling out', tone: 'info' }
}

/** What a version can be imported for: the catalogue's languages and tools (as the server's). */
export const catalogueLangs = ['python', 'node', 'java', 'go', 'r', 'dotnet', 'rust', 'ruff', 'prettier', 'pre-commit', 'uv', 'quarto', 'psql', 'sqlcmd', 'mariadb']

export type ImportFields = { lang: string; platform: string; version: string; url: string; checksum: string; signature_url: string; eol_date: string; notes: string }

/** The import-from-address form as the API takes it, or what to fix in it. */
export function importRequest(f: ImportFields): { body?: Record<string, string>; errors?: Partial<Record<keyof ImportFields, string>> } {
  const version = f.version.trim()
  const url = f.url.trim()
  const signature = f.signature_url.trim()
  const notes = f.notes.trim()
  const sum = readChecksum(f.checksum)
  const errors: Partial<Record<keyof ImportFields, string>> = {}
  if (!f.lang) errors.lang = 'Choose a language or tool.'
  if (!version) errors.version = 'Enter the version, such as 3.12.8.'
  if (!url.startsWith('https://')) errors.url = 'Enter the artifact’s https:// address.'
  if (!sum) errors.checksum = 'Paste a SHA-256 (64 hexadecimal characters) or a SHA-512 (128).'
  if (signature && !signature.startsWith('https://')) errors.signature_url = 'Enter an https:// address, or leave it empty.'
  if (!sum || Object.keys(errors).length > 0) return { errors }
  return {
    body: { lang: f.lang, platform: f.platform, version, url, ...sum, ...(signature && { signature_url: signature }), ...(f.eol_date && { eol_date: f.eol_date }), ...(notes && { notes }) },
  }
}

/** The languages to send from Edit settings, or undefined while the picks match what the igloo has. */
export function changedLanguages(current: { lang: string; version: string }[], picked: Record<string, string>): Record<string, string> | undefined {
  const had = Object.fromEntries(current.map((l) => [l.lang, l.version]))
  const want = { ...had, ...picked }
  return Object.keys(want).some((lang) => (want[lang] ?? '') !== (had[lang] ?? '')) ? chosenRuntimes(want) : undefined
}
