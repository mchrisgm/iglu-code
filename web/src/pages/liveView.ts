import type { components } from '../api/schema'
import { severityNames, severityTone, type Severity } from './alertView'
import { changeTitle } from './changeView'
import { stateOf } from './hostingView'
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

/** Something that happened, for the events feed: an igloo (status) or a site (site) changing state, or an audited action. */
export type LiveEvent = {
  at: string
  igloo?: string
  name: string
  kind: string
  from?: string
  to?: string
  /** An audited action on the object of type target; detail is the word that completes it, such as approved. */
  action?: string
  detail?: string
  target?: string
  id?: string
}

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

/** An igloo's status: the live one, unless the igloo as loaded has changed since those figures were read. */
export function statusNow(igloo: { status: string; status_at: string }, live: { igloo?: LiveIgloo; sampledAt?: string }): string {
  return live.igloo && live.sampledAt && Date.parse(live.sampledAt) >= Date.parse(igloo.status_at) ? live.igloo.status : igloo.status
}

export type SortKey = 'status' | 'name' | 'owner' | 'kind' | 'apps' | 'template' | 'node' | 'uptime' | 'idle' | 'cpu' | 'memory' | 'netIn' | 'netOut' | 'disk' | 'gpus' | 'sessions' | 'data' | 'sites' | 'jobs'

export type Filters = {
  q: string
  status: string
  group: string // a group id: igloos whose owner is in it
  owner: string
  template: string
  node: string
  hot: boolean // CPU above 80%
  idle: boolean // idle for more than two hours
  firm: boolean // hosts a site the whole firm can open
  alerts: boolean // has unresolved alerts
}

export const noFilters: Filters = { q: '', status: '', group: '', owner: '', template: '', node: '', hot: false, idle: false, firm: false, alerts: false }

const templateOf = (ig: LiveIgloo) => (ig.template ? `${ig.template} ${ig.version}` : '')

/** The igloos the filters and search let through. */
export function filterIgloos(igloos: LiveIgloo[], f: Filters): LiveIgloo[] {
  const q = f.q.trim().toLowerCase()
  return igloos.filter(
    (ig) =>
      (!f.status || ig.status === f.status) &&
      (!f.group || ig.groups.some((g) => g.id === f.group)) &&
      (!f.owner || ig.ownerId === f.owner) &&
      (!f.template || ig.template === f.template) &&
      (!f.node || ig.node === f.node) &&
      (!f.hot || (ig.cpu ?? 0) > 0.8) &&
      (!f.idle || (ig.status === 'running' && ig.idle > 2 * 3600)) &&
      (!f.alerts || ig.alerts > 0) &&
      (!f.firm || ig.sites.some((s) => s.exposure === 'firm')) &&
      (!q || [ig.name, ig.owner, ig.ip, templateOf(ig), ig.node, ...ig.apps, ...ig.sites.map((s) => s.name), ...ig.jobs.map((j) => j.name)].some((v) => v.toLowerCase().includes(q))),
  )
}

/** Sorted copy; missing values (a stopped igloo's CPU) always last. */
export function sortIgloos(igloos: LiveIgloo[], key: SortKey, descending: boolean): LiveIgloo[] {
  const value = (ig: LiveIgloo): string | number | null => {
    if (key === 'template') return templateOf(ig)
    if (key === 'apps') return ig.apps.join(', ')
    if (key === 'sessions' || key === 'sites' || key === 'jobs') return ig[key].length
    if (key === 'data') return ig.dataSources.length
    return ig[key] ?? null
  }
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

/** Groups for the group filter, by name; two groups of the same name are told apart by their owners' rows. */
export function groups(igloos: LiveIgloo[]): { id: string; name: string }[] {
  const seen = new Map<string, string>()
  for (const ig of igloos) for (const g of ig.groups) seen.set(g.id, g.name)
  return [...seen].map(([id, name]) => ({ id, name })).sort((a, b) => a.name.localeCompare(b.name))
}

/** The owner's primary group, or an empty string. */
export const primaryGroup = (ig: LiveIgloo) => ig.groups[0]?.name ?? ''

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
/** How many GPUs it holds, and how busy they are where the driver says: "1 · 65%". */
export const gpuCell = (ig: LiveIgloo) => (ig.gpus ? `${ig.gpus}${ig.gpu == null ? '' : ` · ${percentText(ig.gpu)}`}` : '–')
export const netText = (n: number | null | undefined) => (n == null ? '–' : rateText(n))
export const diskText = (ig: LiveIgloo) => (ig.disk == null ? '–' : percentText(ig.disk))

/** Who is in the igloo and in which apps: "Bob Brown in vscode, a tunnel to port 8501". */
export function sessionText(ig: LiveIgloo): string {
  const apps = new Map<string, string[]>()
  for (const s of ig.sessions) apps.set(s.user, [...(apps.get(s.user) ?? []), s.kind === 'tunnel' ? `a tunnel to ${s.app}` : s.kind === 'collaboration' ? `a session as ${s.app}` : s.app])
  return [...apps].map(([user, list]) => `${user} in ${list.join(', ')}`).join('; ')
}

const flagNames = { quarantined: 'Quarantined', legalHold: 'Legal hold', updateAvailable: 'Update available', templateBlocked: 'Blocked template', setupFailed: 'Setup failed', practice: 'Practice' } as const

/** The flags a row shows beside its name, worst first (spec §19.5). */
export function flags(ig: LiveIgloo): { label: string; tone: 'danger' | 'neutral' | 'info' }[] {
  const tones = { quarantined: 'danger', templateBlocked: 'danger', setupFailed: 'danger', legalHold: 'neutral', updateAvailable: 'info', practice: 'info' } as const
  return (Object.keys(tones) as (keyof typeof tones)[]).filter((k) => ig[k]).map((k) => ({ label: flagNames[k], tone: tones[k] }))
}

/** The badge of an igloo's unresolved alerts, toned by the worst of them (spec §19.5). */
export function alertBadge(ig: LiveIgloo): { label: string; tone: 'danger' | 'info' | 'neutral'; title: string } | undefined {
  if (!ig.alerts) return undefined
  const worst = ig.alertSeverity as Severity
  return { label: count(ig.alerts, 'alert'), tone: severityTone[worst], title: `${count(ig.alerts, 'unresolved alert')}, ${ig.alerts > 1 ? 'the worst ' : ''}${severityNames[worst].toLowerCase()}` }
}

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

/** A node's badge: Proxmox's word for one that is not online, else what Iglu does with it and how far a drain is. */
export function nodeBadge(n: Pick<components['schemas']['LiveNode'], 'status' | 'state' | 'toMove'>): { label: string; tone: 'info' | 'neutral' | 'danger' } {
  if (n.status !== 'online') return { label: n.status, tone: 'danger' }
  if (n.state === 'draining') return { label: `Draining, ${n.toMove} to move`, tone: 'neutral' }
  if (n.state === 'maintenance') return { label: 'Maintenance', tone: 'neutral' }
  return { label: 'Online', tone: 'info' }
}

const count = (n: number, one: string, many = `${one}s`) => `${n} ${n === 1 ? one : many}`

/** Whom a freeze or an emergency stop covers. */
const haltScope = (scope: string, targets: number) =>
  scope === 'all' ? 'every igloo' : scope === 'users' ? `the igloos of ${count(targets, 'person', 'people')}` : scope === 'tag' ? 'the igloos with a tag' : `the igloos of ${count(targets, scope.replace(/s$/, ''))}`

/** A freeze in force or an emergency stop under way, in a sentence (spec §15.1). */
export function haltText(h: components['schemas']['LiveHalt']): string {
  if (h.kind === 'emergency_stop') return `Emergency stop of ${haltScope(h.scope, h.targets)}: ${h.finished} of ${count(h.total, 'igloo')} done.`
  return `Freeze on ${haltScope(h.scope, h.targets)}: none can be created, started or resumed.${h.message ? ` “${h.message}”` : ''}`
}

/** What a worker's dot says. */
export const workerStateText = { ok: 'Working', failing: 'Last run failed', silent: 'No heartbeat', standby: 'Waiting for a server to lead' } as const

const decided = (detail?: string) => (detail === 'approved' ? 'approved' : detail === 'pending' ? 'approved once, and waits for another approver' : 'refused')

/** The audited actions of the feed in words (internal/live/feed.go). */
const actionText: Record<string, (e: LiveEvent) => string> = {
  'igloo.create': (e) => `${e.name} was created`,
  'igloo.quarantine': (e) => `${e.name} was quarantined`,
  'igloo.release': (e) => `${e.name} was released from quarantine`,
  'igloo.legal_hold': (e) => (e.detail === 'true' ? `${e.name} was put on legal hold` : `The legal hold on ${e.name} was lifted`),
  'access_request.decide': (e) => `An access request was ${decided(e.detail)}`,
  'data_request.decide': (e) => `A request for a data source was ${decided(e.detail)}`,
  'download.approve': (e) => `A download from ${e.name} was ${decided(e.detail)}`,
  'download.reject': (e) => `A download from ${e.name} was refused`,
  'duplicate.approve': (e) => `Duplicating ${e.name} was ${decided(e.detail)}`,
  'duplicate.reject': (e) => `Duplicating ${e.name} was refused`,
  'change_request.propose': (e) => `Change proposed: ${change(e)}`,
  'change_request.approve': (e) => `Change approved: ${change(e)}`,
  'change_request.reject': (e) => `Change refused: ${change(e)}`,
  'change_request.withdraw': (e) => `Change withdrawn: ${change(e)}`,
  'change_request.emergency': (e) => `Emergency change made: ${change(e)}`,
  'change_request.review': (e) => `Emergency change reviewed: ${change(e)}`,
  'ops.freeze': (e) => (e.detail === 'all' ? 'A freeze on every igloo was set' : `A freeze on some ${e.detail} was set`),
  'ops.freeze_lift': () => 'A freeze was lifted',
  'ops.emergency_stop': (e) => (e.detail === 'all' ? 'An emergency stop of every igloo began' : `An emergency stop by ${e.detail} began`),
  'ops.emergency_stop_restore': () => 'The networks an emergency stop cut were restored',
  'site.create': (e) => `The site ${e.name} was created`,
  'site.revoke': (e) => `The site ${e.name} was taken offline for good`,
  'alert.raise': (e) => `${severityNames[(e.detail ?? 'low') as Severity]} alert: ${e.name}`,
  'site.expire': (e) => `The site ${e.name} expired`,
}

const change = (e: LiveEvent) => changeTitle({ operation: e.detail ?? '' }).toLowerCase()

/** An event in words. */
export function eventText(e: LiveEvent): string {
  if (e.kind === 'status') return `${e.name} went from ${liveStatus(e.from ?? '')} to ${liveStatus(e.to ?? '')}`
  if (e.kind === 'site') return `The site ${e.name} went from ${stateOf(e.from ?? '').label} to ${stateOf(e.to ?? '').label}`
  return actionText[e.action ?? '']?.(e) ?? e.name
}

/** The page of the object an event is about (spec §19.5). */
export function eventLink(e: LiveEvent): string {
  if (e.kind === 'site' || e.target === 'site') return '/admin/hosting'
  if (e.kind === 'status') return `/igloos/${e.igloo}`
  switch (e.target) {
    case 'igloo':
      return `/igloos/${e.id}`
    case 'alert':
      return `/admin/alerts/${e.id}`
    case 'change_request':
      return `/admin/changes/${e.id}`
    case 'download':
      return `/approvals/downloads/${e.id}`
    case 'freeze':
    case 'emergency_stop':
      return '/admin/operations'
    default: // access and data requests
      return '/requests'
  }
}

/** A status in words; one this page does not know yet is shown as it is. */
export const liveStatus = (s: string) => statusLabel(s as IglooStatus) ?? s

export const kindText = (kind: string) => (kind === 'lxc' ? 'Container' : kind === 'vm_linux' ? 'VM' : kind === 'vm_windows' ? 'Windows' : kind)

type CSVField = [header: string, value: (ig: LiveIgloo) => string | number | null | undefined]

/** A column of the igloos table: its grid width, the narrowest it may be (rem) and what it adds to a CSV. */
export type Column = { key: SortKey; label: string; numeric?: boolean; width: string; min: number; csv: CSVField[] }

const share = (v: number | null | undefined) => (v == null ? null : Math.round(v * 1000) / 10)

export const columns: Column[] = [
  { key: 'status', label: 'Status', width: '8rem', min: 8, csv: [['Status', (ig) => liveStatus(ig.status)]] },
  { key: 'name', label: 'Name', width: 'minmax(16rem, 1.6fr)', min: 16, csv: [['Name', (ig) => ig.name], ['Alerts', (ig) => ig.alerts], ...(['quarantined', 'legalHold', 'updateAvailable', 'templateBlocked', 'setupFailed', 'practice'] as const).map((k): CSVField => [flagNames[k], (ig) => (ig[k] ? 'yes' : 'no')])] },
  { key: 'owner', label: 'Owner', width: 'minmax(9rem, 1fr)', min: 9, csv: [['Owner', (ig) => ig.owner], ['Primary group', primaryGroup], ['Groups', (ig) => ig.groups.map((g) => g.name).join('; ')]] },
  { key: 'kind', label: 'Kind', width: '6rem', min: 6, csv: [['Kind', (ig) => kindText(ig.kind)]] },
  { key: 'apps', label: 'Apps', width: 'minmax(7rem, 1fr)', min: 7, csv: [['Apps', (ig) => ig.apps.join('; ')]] },
  { key: 'template', label: 'Template', width: 'minmax(7rem, 1fr)', min: 7, csv: [['Template', (ig) => ig.template], ['Version', (ig) => ig.version]] },
  { key: 'node', label: 'Node', width: 'minmax(8rem, 1fr)', min: 8, csv: [['Node', (ig) => ig.node], ['IP', (ig) => ig.ip]] },
  { key: 'uptime', label: 'Up for', numeric: true, width: '5.5rem', min: 5.5, csv: [['Up for (s)', (ig) => (ig.status === 'running' ? ig.uptime : null)]] },
  { key: 'idle', label: 'Idle for', numeric: true, width: '5.5rem', min: 5.5, csv: [['Idle for (s)', (ig) => (ig.status === 'running' ? ig.idle : null)]] },
  { key: 'cpu', label: 'CPU', numeric: true, width: '7.5rem', min: 7.5, csv: [['CPU (%)', (ig) => share(ig.cpu)]] },
  { key: 'memory', label: 'Memory', numeric: true, width: '10rem', min: 10, csv: [['Memory (bytes)', (ig) => ig.memory], ['Memory limit (bytes)', (ig) => ig.memoryMax]] },
  { key: 'netIn', label: 'Net in', numeric: true, width: '6rem', min: 6, csv: [['Net in (bytes/s)', (ig) => (ig.netIn == null ? null : Math.round(ig.netIn))]] },
  { key: 'netOut', label: 'Net out', numeric: true, width: '6rem', min: 6, csv: [['Net out (bytes/s)', (ig) => (ig.netOut == null ? null : Math.round(ig.netOut))]] },
  { key: 'disk', label: 'Disk', numeric: true, width: '4.5rem', min: 4.5, csv: [['Disk (%)', (ig) => share(ig.disk)]] },
  { key: 'gpus', label: 'GPUs', numeric: true, width: '6rem', min: 6, csv: [['GPUs', (ig) => ig.gpus], ['GPU use (%)', (ig) => share(ig.gpu)], ['GPU memory (%)', (ig) => share(ig.gpuMemory)]] },
  { key: 'sessions', label: 'Sessions', width: 'minmax(9rem, 1fr)', min: 9, csv: [['Sessions', (ig) => ig.sessions.length], ['In the igloo', sessionText]] },
  { key: 'jobs', label: 'Running jobs', width: 'minmax(9rem, 1fr)', min: 9, csv: [['Running jobs', (ig) => ig.jobs.map((j) => j.name).join('; ')]] },
  { key: 'data', label: 'Data', width: 'minmax(8rem, 1fr)', min: 8, csv: [['Data sources', (ig) => ig.dataSources.map((d) => (d.prod ? `${d.name} (PROD)` : d.name)).join('; ')]] },
  { key: 'sites', label: 'Sites', width: 'minmax(10rem, 1.2fr)', min: 10, csv: [['Sites', (ig) => ig.sites.map((s) => `${s.name} (${s.exposure}, ${s.state})`).join('; ')]] },
]

/** Columns that cannot be hidden: a row needs its name. */
export const fixedColumns: SortKey[] = ['name']

/**
 * One CSV field. Quotes when needed, and a leading = + - @ tab or return gets
 * a ' so a spreadsheet never runs a name or template as a formula.
 */
export function csvField(v: string | number | null | undefined): string {
  if (v == null) return ''
  if (typeof v === 'number') return String(v)
  const safe = /^[=+\-@\t\r]/.test(v) ? `'${v}` : v
  return /[",\r\n]/.test(safe) ? `"${safe.replaceAll('"', '""')}"` : safe
}

/** The current view as CSV: the rows shown, in their order, with the columns shown. */
export function toCSV(rows: LiveIgloo[], shown: Column[]): string {
  const fields = shown.flatMap((c) => c.csv)
  const lines = [fields.map(([h]) => csvField(h)).join(',')]
  for (const ig of rows) lines.push(fields.map(([, value]) => csvField(value(ig))).join(','))
  return lines.join('\r\n') + '\r\n'
}

/** A saved view: filters, sort and hidden columns under a name. */
export type View = { name: string; filters: Filters; sort: { key: SortKey; descending: boolean }; hidden: SortKey[] }

const sortKeys = new Set<string>(columns.map((c) => c.key))
export const viewsKey = 'iglu.live.views'
export const maxViews = 20

/** Reads saved views, dropping anything malformed (the value is the browser's, and may be old or edited). */
export function parseViews(raw: string | null): View[] {
  let data: unknown
  try {
    data = JSON.parse(raw ?? '[]')
  } catch {
    return []
  }
  if (!Array.isArray(data)) return []
  const str = (v: unknown) => (typeof v === 'string' ? v.slice(0, 200) : '')
  const out: View[] = []
  for (const v of data.slice(0, maxViews)) {
    if (!v || typeof v !== 'object' || typeof v.name !== 'string' || !v.name.trim()) continue
    const f = v.filters ?? {}
    const key = sortKeys.has(v.sort?.key) ? (v.sort.key as SortKey) : 'name'
    out.push({
      name: v.name.trim().slice(0, 60),
      filters: { q: str(f.q), status: str(f.status), group: str(f.group), owner: str(f.owner), template: str(f.template), node: str(f.node), hot: f.hot === true, idle: f.idle === true, firm: f.firm === true, alerts: f.alerts === true },
      sort: { key, descending: v.sort?.descending === true },
      hidden: Array.isArray(v.hidden) ? v.hidden.filter((k: unknown): k is SortKey => typeof k === 'string' && sortKeys.has(k) && !fixedColumns.includes(k as SortKey)) : [],
    })
  }
  return out
}

/** Saves a view, replacing one of the same name; the newest first, at most maxViews. */
export const withView = (views: View[], v: View) => [v, ...views.filter((x) => x.name !== v.name)].slice(0, maxViews)
