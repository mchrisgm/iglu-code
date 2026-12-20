import type { components } from '../api/schema'
import { bytesText, percentText, rateText } from './iglooPageView'
import { statusLabel, type IglooStatus } from './iglooView'

export type Snapshot = components['schemas']['LiveSnapshot']
export type LiveIgloo = components['schemas']['LiveIgloo']
export type Header = components['schemas']['LiveHeader']

/** What changed between two samples: only changed fields (spec §19.5). */
export type Delta = {
  sampledAt: string
  igloos?: Record<string, Partial<LiveIgloo>>
  added?: LiveIgloo[]
  removed?: string[]
  header?: Partial<Header>
}

/** An igloo changing status, for the events feed. */
export type LiveEvent = { at: string; igloo: string; name: string; kind: string; from?: string; to?: string }

/** Samples kept per igloo for the sparklines: ten minutes at five seconds. */
export const historyLength = 120

const appendCapped = <T,>(values: T[] | null | undefined, v: T) => [...(values ?? []), v].slice(-historyLength)

/** Applies a delta to a snapshot, and adds the new sample to each running igloo's history. */
export function applyDelta(snap: Snapshot, d: Delta): Snapshot {
  const removed = new Set(d.removed ?? [])
  const igloos = snap.igloos.filter((ig) => !removed.has(ig.id)).map((ig) => (d.igloos?.[ig.id] ? { ...ig, ...d.igloos[ig.id] } : ig))
  igloos.push(...(d.added ?? []))
  const history: Snapshot['history'] = {}
  for (const ig of igloos) {
    const h = snap.history[ig.id] ?? { cpu: [], memory: [] }
    history[ig.id] = ig.cpu != null && ig.memory != null && d.sampledAt !== snap.sampledAt ? { cpu: appendCapped(h.cpu, ig.cpu), memory: appendCapped(h.memory, ig.memory) } : h
  }
  return { sampledAt: d.sampledAt, header: { ...snap.header, ...d.header }, igloos, history }
}

export type SortKey = 'status' | 'name' | 'owner' | 'kind' | 'template' | 'node' | 'uptime' | 'idle' | 'cpu' | 'memory' | 'netIn' | 'netOut' | 'disk'

export type Filters = {
  q: string
  status: string
  owner: string
  template: string
  node: string
  hot: boolean // CPU above 80%
  idle: boolean // idle for more than two hours
}

export const noFilters: Filters = { q: '', status: '', owner: '', template: '', node: '', hot: false, idle: false }

const templateOf = (ig: LiveIgloo) => (ig.template ? `${ig.template} ${ig.version}` : '')

/** The igloos the filters and search let through. */
export function filterIgloos(igloos: LiveIgloo[], f: Filters): LiveIgloo[] {
  const q = f.q.trim().toLowerCase()
  return igloos.filter(
    (ig) =>
      (!f.status || ig.status === f.status) &&
      (!f.owner || ig.ownerId === f.owner) &&
      (!f.template || ig.template === f.template) &&
      (!f.node || ig.node === f.node) &&
      (!f.hot || (ig.cpu ?? 0) > 0.8) &&
      (!f.idle || (ig.status === 'running' && ig.idle > 2 * 3600)) &&
      (!q || [ig.name, ig.owner, ig.ip, templateOf(ig), ig.node].some((v) => v.toLowerCase().includes(q))),
  )
}

/** Sorted copy; missing values (a stopped igloo's CPU) always last. */
export function sortIgloos(igloos: LiveIgloo[], key: SortKey, descending: boolean): LiveIgloo[] {
  const value = (ig: LiveIgloo): string | number | null => (key === 'template' ? templateOf(ig) : (ig[key] ?? null))
  return [...igloos].sort((a, b) => {
    const x = value(a)
    const y = value(b)
    if (x === null || y === null) return x === y ? a.name.localeCompare(b.name) : x === null ? 1 : -1
    const order = typeof x === 'number' && typeof y === 'number' ? x - y : String(x).localeCompare(String(y))
    return (descending ? -order : order) || a.name.localeCompare(b.name)
  })
}

/** The choices for a filter: each value once, in order. */
export const choices = (igloos: LiveIgloo[], pick: (ig: LiveIgloo) => string) =>
  [...new Set(igloos.map(pick).filter(Boolean))].sort((a, b) => a.localeCompare(b))

/** Owners for the owner filter, by name. */
export function owners(igloos: LiveIgloo[]): { id: string; name: string }[] {
  const seen = new Map<string, string>()
  for (const ig of igloos) seen.set(ig.ownerId, ig.owner)
  return [...seen].map(([id, name]) => ({ id, name })).sort((a, b) => a.name.localeCompare(b.name))
}

/** A duration in seconds as its largest units: 45 s, 12 min, 3 h 5 min, 2 d 4 h. */
export function durationText(seconds: number): string {
  if (seconds < 60) return `${Math.max(0, Math.floor(seconds))} s`
  const m = Math.floor(seconds / 60)
  if (m < 60) return `${m} min`
  const h = Math.floor(m / 60)
  if (h < 24) return m % 60 ? `${h} h ${m % 60} min` : `${h} h`
  const d = Math.floor(h / 24)
  return h % 24 ? `${d} d ${h % 24} h` : `${d} d`
}

export const cpuText = (ig: LiveIgloo) => (ig.cpu == null ? '–' : percentText(ig.cpu))
export const memoryText = (ig: LiveIgloo) => (ig.memory == null ? '–' : ig.memoryMax ? `${bytesText(ig.memory)} of ${bytesText(ig.memoryMax)}` : bytesText(ig.memory))
export const netText = (n: number | null | undefined) => (n == null ? '–' : rateText(n))
export const diskText = (ig: LiveIgloo) => (ig.disk == null ? '–' : percentText(ig.disk))

/** The points of a sparkline in a width × height box, oldest on the left; empty under two samples. */
export function sparkline(values: number[] | null | undefined, max: number, width: number, height: number): string {
  if (!values || values.length < 2 || max <= 0) return ''
  const step = width / (historyLength - 1)
  const start = width - step * (values.length - 1)
  return values.map((v, i) => `${(start + i * step).toFixed(1)},${(height - (Math.min(v, max) / max) * height).toFixed(1)}`).join(' ')
}

/** The rows a virtualised list draws: those in view, plus a few either side so scrolling shows no gap. */
export function windowed(count: number, scrollTop: number, viewport: number, rowHeight: number, overscan = 8): { first: number; last: number } {
  const first = Math.max(0, Math.floor(scrollTop / rowHeight) - overscan)
  const last = Math.min(count, Math.ceil((scrollTop + viewport) / rowHeight) + overscan)
  return { first, last }
}

/** What a worker's dot says. */
export const workerStateText = { ok: 'Working', failing: 'Last run failed', silent: 'No heartbeat' } as const

/** An event in words. */
export const eventText = (e: LiveEvent) =>
  e.kind === 'status' ? `${e.name} went from ${liveStatus(e.from ?? '')} to ${liveStatus(e.to ?? '')}` : e.name

/** A status in words; one this page does not know yet is shown as it is. */
export const liveStatus = (s: string) => statusLabel(s as IglooStatus) ?? s
