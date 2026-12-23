import type { components } from '../api/schema'

export type DownloadRequest = components['schemas']['DownloadRequest']
export type DownloadExport = components['schemas']['DownloadExport']
export type ManifestFile = components['schemas']['ManifestFile']
export type DownloadPreview = components['schemas']['DownloadPreview']
export type DownloadGroupStats = components['schemas']['DownloadGroupStats']
export type DLPPattern = components['schemas']['DLPPattern']

/** How many files one request carries (spec §16.2). */
export const maxFiles = 20

export const statusNames: Record<DownloadRequest['status'], string> = {
  preparing: 'Being made',
  pending: 'Waiting for approval',
  approved: 'Approved',
  rejected: 'Rejected',
  expired: 'Expired',
  failed: 'Failed',
}

const tones = { preparing: 'info', pending: 'info', approved: 'running', rejected: 'danger', expired: 'neutral', failed: 'danger' } as const
export const statusTone = (s: DownloadRequest['status']) => tones[s]

/** Whether an approved request's link still works now. */
export const linkReady = (r: DownloadRequest, now: Date) =>
  r.status === 'approved' && r.kind !== 'duplicate' && !r.site && (r.uses_left ?? 0) > 0 && r.link_expires_at !== undefined && new Date(r.link_expires_at) > now

/** "45 min", "3 h 20 min", "2 d 4 h": a span of time to the nearest minute. */
export function durationText(seconds: number): string {
  const minutes = Math.max(1, Math.round(seconds / 60))
  if (minutes < 60) return `${minutes} min`
  const hours = Math.floor(minutes / 60)
  if (hours < 24) return minutes % 60 ? `${hours} h ${minutes % 60} min` : `${hours} h`
  const days = Math.floor(hours / 24)
  return hours % 24 ? `${days} d ${hours % 24} h` : `${days} d`
}

/** The chosen files with path added or taken away, at most maxFiles, in the order chosen. */
export function toggled(chosen: string[], path: string, on: boolean): string[] {
  if (!on) return chosen.filter((p) => p !== path)
  return chosen.includes(path) || chosen.length >= maxFiles ? chosen : [...chosen, path]
}

/** A path inside the work folder: "." is the folder itself. */
export const within = (folder: string, name: string) => (folder === '.' ? name : `${folder}/${name}`)

/** What a request is for, in a few words: "notes.md", "notes.md and 2 more" or "Publish ops-docs (12 files)". */
export function filesText(r: DownloadRequest): string {
  if (r.kind === 'duplicate') return `Duplicate ${r.igloo_name}`
  if (r.kind === 'work') return `Work folder of ${r.igloo_name}`
  if (r.site) return `Publish ${r.site.name} (${r.file_count === 1 ? '1 file' : `${r.file_count} files`})`
  const first = r.files[0]?.path.split('/').pop() ?? ''
  return r.file_count > 1 ? `${first} and ${r.file_count - 1} more` : first
}

/** "1,204 files, without node_modules": what an export holds. */
export const exportText = (x: DownloadExport): string =>
  [x.files === 1 ? '1 file' : `${x.files.toLocaleString('en')} files`, ...(x.without.length > 0 ? [`without ${new Intl.ListFormat('en').format(x.without)}`] : [])].join(', ')

/** "62%": an approval rate; a dash when nothing was decided. */
export const rateText = (s: DownloadGroupStats) => (s.approved + s.rejected === 0 ? '–' : `${Math.round(s.approval_rate * 100)}%`)

/** A DLP pattern as the editor holds it. */
export type PatternDraft = { id: string; name: string; description: string; regex: string }

export const patternDraft = (p?: DLPPattern): PatternDraft => ({ id: p?.id ?? '', name: p?.name ?? '', description: p?.description ?? '', regex: p?.regex ?? '' })

/** A draft kept across a sign-in for step-up, if it is one. */
export function keptPattern(kept: unknown): PatternDraft | undefined {
  if (typeof kept !== 'object' || kept === null) return undefined
  const d = kept as Record<string, unknown>
  return ['id', 'name', 'description', 'regex'].every((k) => typeof d[k] === 'string') ? (d as PatternDraft) : undefined
}

/** Whether a sample line matches an expression, for trying a pattern before saving; undefined when JavaScript can't read it. */
export function tryPattern(regex: string, sample: string): boolean | undefined {
  try {
    return new RegExp(regex).test(sample)
  } catch {
    return undefined
  }
}
