import type { components } from '../api/schema'

export type LogLine = components['schemas']['LogLine']
export type LogSource = 'platform' | 'audit' | 'egress' | 'data' | 'edge' | 'provisioning'
/** A line in the viewer's buffer, with the source it came from. */
export type Buffered = LogLine & { source: LogSource }
/** What the console sends for a log topic each tick (spec §19.5). */
export type LogBatch = { topic: string; lines: LogLine[]; skipped: number }

/**
 * The sources this console offers, the permission each needs (for the whole
 * organisation, or for one igloo's owner when reading that igloo's lines), and
 * where its older lines are read: by time (`until`), or for those kept by
 * number, by line (`before`).
 */
export const logSources: { key: LogSource; label: string; needs: string; path: string; byNumber: boolean }[] = [
  { key: 'platform', label: 'Platform', needs: 'ops.logs.read', path: '/api/admin/logs/platform', byNumber: false },
  { key: 'provisioning', label: 'Provisioning', needs: 'ops.logs.read', path: '/api/admin/logs/platform?event=provision.', byNumber: false },
  { key: 'egress', label: 'Egress', needs: 'ops.logs.read', path: '/api/admin/logs/egress', byNumber: true },
  { key: 'data', label: 'Data', needs: 'ops.logs.read', path: '/api/admin/logs/data', byNumber: true },
  { key: 'edge', label: 'Edge', needs: 'ops.logs.read', path: '/api/admin/logs/edge', byNumber: true },
  { key: 'audit', label: 'Audit', needs: 'audit.read', path: '/api/admin/logs/audit', byNumber: true },
]

/** A source's topic, or that of one igloo's lines in it. */
export const topicOf = (s: LogSource, igloo?: string) => (igloo ? `logs:${s}:${igloo}` : `logs:${s}`)
export const sourceOf = (topic: string, igloo?: string): LogSource | undefined => logSources.find((s) => topicOf(s.key, igloo) === topic)?.key

/** Lines the viewer keeps; older ones fall off the top. */
export const bufferMax = 2000

export const levels = ['DEBUG', 'INFO', 'WARN', 'ERROR'] as const
const rank = (level: string) => {
  const i = levels.indexOf(level as (typeof levels)[number])
  return i < 0 ? 1 : i // an unknown level counts as INFO
}

const key = (l: Buffered) => (l.seq > 0 ? `${l.source}:${l.seq}` : `${l.source}:${l.ts}:${l.msg}`)

/** Adds lines to the buffer in time order, once each, keeping the newest bufferMax. */
export function merge(buffer: Buffered[], lines: Buffered[]): Buffered[] {
  if (lines.length === 0) return buffer
  const seen = new Set(buffer.map(key))
  const added = lines.filter((l) => {
    const k = key(l)
    if (seen.has(k)) return false
    seen.add(k)
    return true
  })
  if (added.length === 0) return buffer
  // Date.parse, not string order: the server may write fractional seconds of any length.
  const all = [...buffer, ...added].sort((a, b) => Date.parse(a.ts) - Date.parse(b.ts))
  return all.length > bufferMax ? all.slice(all.length - bufferMax) : all
}

export type LogFilters = { level: string; q: string }

/** The lines shown: at least the chosen level, and containing the search text in any case. */
export function visibleLines(buffer: Buffered[], sources: LogSource[], f: LogFilters): Buffered[] {
  return buffer.filter((l) => sources.includes(l.source) && shows(l, f))
}

/** Whether a line is at least the chosen level and contains the search text in any case. */
export const shows = (l: LogLine, f: LogFilters) => rank(l.level) >= rank(f.level) && (!f.q.trim() || l.msg.toLowerCase().includes(f.q.trim().toLowerCase()))

/** Splits text around each match of q, any case, so the matches can be marked. */
export function highlight(text: string, q: string): { text: string; match: boolean }[] {
  const needle = q.trim().toLowerCase()
  if (!needle) return [{ text, match: false }]
  const parts: { text: string; match: boolean }[] = []
  const lower = text.toLowerCase()
  let at = 0
  for (let i = lower.indexOf(needle); i >= 0; i = lower.indexOf(needle, at)) {
    if (i > at) parts.push({ text: text.slice(at, i), match: false })
    parts.push({ text: text.slice(i, i + needle.length), match: true })
    at = i + needle.length
  }
  if (at < text.length) parts.push({ text: text.slice(at), match: false })
  return parts
}

/** The buffer as JSON lines, each one as Iglu wrote it, for copy and download. */
export const toJSONLines = (lines: Buffered[]) => lines.map((l) => JSON.stringify({ source: l.source, ...l.line })).join('\n') + '\n'

/** A datetime-local value as an RFC 3339 time, or undefined when it is not a time. */
export function jumpTime(value: string): string | undefined {
  const t = new Date(value)
  return value && !Number.isNaN(t.getTime()) ? t.toISOString() : undefined
}

/** Splits streamed JSON lines: the whole lines read so far, and the unfinished rest. */
export function splitLines<T = LogLine>(text: string): [T[], string] {
  const parts = text.split('\n')
  const rest = parts.pop() ?? ''
  return [parts.filter((p) => p.trim() !== '').map((p) => JSON.parse(p) as T), rest]
}
