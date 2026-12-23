import type { components } from '../api/schema'
import { domainsFrom } from './egressSetView'

type Schemas = components['schemas']
export type Severity = Schemas['AlertSeverity']
export type AlertCounts = Schemas['AlertCounts']
export type Alert = Schemas['Alert']
export type AlertStatus = Schemas['AlertStatus']
export type AlertDetail = Schemas['AlertDetail']
export type AlertAction = Schemas['AlertAction']
export type AlertPage = { alerts: Alert[]; next_before?: string; unresolved: AlertCounts }
export type AnomalyRule = Schemas['AnomalyRule']
export type AnomalySignal = Schemas['AnomalySignal']
export type AnomalyRules = { rules: AnomalyRule[]; signals: AnomalySignal[]; suggestions: Schemas['ExemptionSuggestion'][] }
type Evidence = AlertDetail['evidence']
type Unit = AnomalySignal['unit']

/** Severities, worst first. */
export const severities: Severity[] = ['critical', 'high', 'medium', 'low']
export const severityNames: Record<Severity, string> = { critical: 'Critical', high: 'High', medium: 'Medium', low: 'Low' }
export const severityTone: Record<Severity, 'danger' | 'info' | 'neutral'> = { critical: 'danger', high: 'danger', medium: 'info', low: 'neutral' }

export const statusNames: Record<AlertStatus, string> = { open: 'Open', acknowledged: 'Acknowledged', resolved: 'Resolved', false_positive: 'False positive' }
export const isClosed = (a: Alert) => a.status === 'resolved' || a.status === 'false_positive'

/** How many alerts of each severity there are: "1 critical, 2 high". */
export const countsText = (counts: AlertCounts) =>
  severities
    .filter((s) => counts[s] > 0)
    .map((s) => `${counts[s].toLocaleString()} ${severityNames[s].toLowerCase()}`)
    .join(', ') || 'None'

/** The address of the alerts a page's filters ask for: those not closed yet, unless they say otherwise. */
export function alertsPath(filters: URLSearchParams, me: string, before?: string) {
  const query = new URLSearchParams()
  const status = filters.get('status') ?? ''
  if (status in statusNames) query.append('status', status)
  else if (status !== 'all') ['open', 'acknowledged'].forEach((s) => query.append('status', s))
  if ((filters.get('severity') ?? '') in severityNames) query.set('severity', filters.get('severity')!)
  for (const name of ['rule', 'user', 'igloo']) if (filters.get(name)) query.set(name, filters.get(name)!)
  if (filters.get('mine')) query.set('assignee', me)
  if (before) query.set('before', before)
  return `/api/admin/alerts${query.size ? `?${query}` : ''}`
}

const plural = new Intl.PluralRules('en')
const counted = (n: number, one: string, other: string) => `${n.toLocaleString()} ${plural.select(n) === 'one' ? one : other}`
const round = (n: number) => (n >= 100 ? Math.round(n) : Math.round(n * 10) / 10)

/** An amount in its unit, as an alert says it. */
export function valueText(n: number, unit: Unit): string {
  switch (unit) {
    case 'percent':
      return `${round(n)}%`
    case 'gb':
      return n > 0 && n < 0.1 ? `${Math.round(n * 1024)} MB` : `${round(n).toLocaleString()} GB`
    case 'times':
      return `${round(n)} times the usual`
    case 'hours':
      return counted(round(n), 'hour', 'hours')
    default:
      return round(n).toLocaleString()
  }
}

/** Whole minutes in the largest unit that fits: "30 minutes", "2 hours", "7 days". */
export function minutesText(n: number): string {
  if (n > 0 && n % 1440 === 0) return counted(n / 1440, 'day', 'days')
  if (n > 0 && n % 60 === 0) return counted(n / 60, 'hour', 'hours')
  return counted(n, 'minute', 'minutes')
}

/** When a rule fires: "Over 90% in 30 minutes". A window of 0 is a signal that looks at now. */
export function limitText(signal: string, unit: Unit, threshold: number, window: number): string {
  const amount = valueText(threshold, unit)
  const more = unit === 'count' || unit === 'hours'
  const limit = signal === 'gpu_idle' ? `Under ${amount}` : more && threshold === 0 ? 'Any' : `${more ? 'More than' : 'Over'} ${amount}`
  return window ? `${limit} ${unit === 'percent' ? 'for' : 'in'} ${minutesText(window)}` : limit
}

/** What the evidence compares with, over the same time; nothing for a rule that does not compare. */
export function usualText(e: Evidence): string {
  if (!e.baseline) return ''
  const usual = (e.baseline * e.window_minutes) / 60
  return `${e.unit === 'gb' ? valueText(usual, 'gb') : counted(round(usual), 'request', 'requests')} in ${minutesText(e.window_minutes)} at a busy time`
}

/** The unit the points of the evidence are in: a rule that compares a site's requests with its usual still counts requests. */
export const pointText = (n: number, unit: Unit) => (unit === 'times' ? counted(round(n), 'request', 'requests') : valueText(n, unit))

const day = 24 * 60

/** The evidence's series with every step in it. One without a record is nothing counted, or a level not measured. */
export function chartOf(e: Evidence): { times: string[]; values: (number | null)[] } {
  if (e.series.length === 0 || e.step_minutes === 0) return { times: e.series.map((p) => p.at), values: e.series.map((p) => p.value) }
  const step = e.step_minutes * 60_000
  const at = (i: number) => new Date(e.series.at(i)!.at).getTime()
  const level = e.unit === 'percent'
  // What is counted by the hour is recorded for a day.
  const shown = Math.max(e.window_minutes, e.step_minutes === 60 ? day : 0)
  const steps = level ? (at(-1) - at(0)) / step + 1 : Math.max(Math.ceil(shown / e.step_minutes), (at(-1) - at(0)) / step + 1)
  const known = new Map(e.series.map((p) => [new Date(p.at).getTime(), p.value]))
  const times = Array.from({ length: Math.round(steps) }, (_, i) => at(-1) - (Math.round(steps) - 1 - i) * step)
  return { times: times.map((t) => new Date(t).toISOString()), values: times.map((t) => known.get(t) ?? (level ? null : 0)) }
}

/** How often something was recorded, and what became of it: "12 times, let through". */
export function outcomeText({ count, outcome }: Evidence['lines'][number]): string {
  if (outcome === 'mb') return `${count.toLocaleString()} MB`
  const times = count === 1 ? 'once' : count > 0 ? counted(count, 'time', 'times') : ''
  return [times, outcome === 'allowed' ? 'let through' : outcome.replaceAll('_', ' ')].filter(Boolean).join(', ')
}

/** What a rule can do, in the words of the rules page. */
export const actionNames: Record<string, string> = {
  alert: 'Raise an alert',
  notify_owner: 'Tell the owner',
  stop: 'Save and stop the igloo',
  quarantine: 'Quarantine the igloo',
  freeze_user: 'Freeze the person, so they can’t start igloos',
}

/** How far an action got; `when` says a time. */
export function actionStatus(a: AlertAction, when: (at: string) => string): string {
  const at = a.at ? ` ${when(a.at)}` : ''
  const why = a.note ? `: ${a.note}` : ''
  switch (a.status) {
    case 'waiting':
      return `Waits until ${a.due_at ? when(a.due_at) : 'later'}, and is dropped if the rule stops firing`
    case 'pending':
      return 'Under way'
    case 'done':
      return `Done${at}`
    case 'failed':
      return `Failed${at}${why}`
    default:
      return `Dropped${at}${why}`
  }
}

const clock = (hour?: number) => `${String(hour ?? 0).padStart(2, '0')}:00`

/** When a rule fires, in one line. */
export function conditionText(r: AnomalyRule, signal: AnomalySignal): string {
  const c = r.condition
  const parts = [limitText(r.signal, signal.unit, r.threshold, signal.max_window_minutes ? r.window_minutes : 0)]
  if (c.no_interactive || c.no_job) parts.push(`while ${[c.no_interactive && 'nobody uses the igloo', c.no_job && 'no job runs'].filter(Boolean).join(' and ')}`)
  if (c.baseline_factor) parts.push(`or ${c.baseline_factor} times the usual`)
  if (c.error_percent) parts.push(`or over ${c.error_percent}% of answers are errors`)
  if (c.new_place) parts.push('or a sign-in from somewhere new')
  if (c.patterns?.length) parts.push(`or a file that matches ${c.patterns.join(' or ')}`)
  if (c.classifications?.length) parts.push(`${c.classifications.join(' or ')} data only`)
  if (c.hosts?.length) parts.push(counted(c.hosts.length, 'host', 'hosts'))
  if (c.keywords?.length) parts.push(counted(c.keywords.length, 'keyword', 'keywords'))
  if (c.from_hour !== undefined) parts.push(`between ${clock(c.from_hour)} and ${clock(c.to_hour)}`)
  return parts.join(', ')
}

/** A rule as the form holds it: numbers as typed, lists of hosts and keywords as text, groups by id. */
export type RuleDraft = {
  id: string
  name: string
  description: string
  signal: string
  severity: Severity
  threshold: string
  window: string
  cooldown: string
  enabled: boolean
  actions: string[]
  scope: string[]
  exempt: string[]
  noInteractive: boolean
  noJob: boolean
  newPlace: boolean
  hosts: string
  keywords: string
  patterns: string[]
  classifications: string[]
  factor: string
  errorPercent: string
  stopAfter: string
  fromHour: string
  toHour: string
}

/** The form for a rule, or for a new one about a signal. */
export function draftOfRule(rule: AnomalyRule | undefined, signal: AnomalySignal): RuleDraft {
  const c = rule?.condition ?? {}
  return {
    id: rule?.id ?? '',
    name: rule?.name ?? '',
    description: rule?.description ?? '',
    signal: signal.id,
    severity: rule?.severity ?? 'medium',
    threshold: String(rule?.threshold ?? (signal.unit === 'percent' ? 90 : 10)),
    window: String(rule?.window_minutes ?? 60),
    cooldown: String(rule?.cooldown_minutes ?? 60),
    enabled: rule?.enabled ?? true,
    actions: rule?.actions ?? ['alert'],
    scope: (rule?.scope_groups ?? []).map((g) => g.id),
    exempt: (rule?.exempt_groups ?? []).map((g) => g.id),
    noInteractive: c.no_interactive ?? false,
    noJob: c.no_job ?? false,
    newPlace: c.new_place ?? false,
    hosts: (c.hosts ?? []).join('\n'),
    keywords: (c.keywords ?? []).join('\n'),
    patterns: c.patterns ?? [],
    classifications: c.classifications ?? ['confidential', 'restricted'],
    factor: String(c.baseline_factor ?? 0),
    errorPercent: String(c.error_percent ?? 0),
    stopAfter: String(c.stop_after_minutes ?? 0),
    fromHour: String(c.from_hour ?? 0),
    toHour: String(c.to_hour ?? 5),
  }
}

/** The numbers of a form that count for a signal, by the field the server names them. */
const numbersOf = (d: RuleDraft, signal: AnomalySignal): [string, string][] => {
  const takes = (field: string) => signal.fields.includes(field)
  return [
    ['threshold', d.threshold],
    ...(signal.max_window_minutes ? [['window_minutes', d.window] as [string, string]] : []),
    ['cooldown_minutes', d.cooldown],
    ...(takes('baseline_factor') ? [['baseline_factor', d.factor] as [string, string]] : []),
    ...(takes('error_percent') ? [['error_percent', d.errorPercent] as [string, string]] : []),
    ...(takes('stop_after_minutes') && d.actions.includes('stop') ? [['stop_after_minutes', d.stopAfter] as [string, string]] : []),
    ...(takes('hours') ? [['hours', d.fromHour] as [string, string], ['hours', d.toHour] as [string, string]] : []),
  ]
}

/** The first number that is missing or is not one, by its field. */
export const missingNumber = (d: RuleDraft, signal: AnomalySignal) => numbersOf(d, signal).find(([, typed]) => typed.trim() === '' || !Number.isFinite(Number(typed)))?.[0]

/** What the form sends: only what the signal takes. */
export function bodyOf(d: RuleDraft, signal: AnomalySignal): Omit<Schemas['AnomalyRuleDraft'], 'version'> {
  const takes = (field: string, set: unknown = true) => signal.fields.includes(field) && Boolean(set)
  return {
    name: d.name,
    description: d.description,
    condition: {
      ...(takes('no_interactive', d.noInteractive) && { no_interactive: true }),
      ...(takes('no_job', d.noJob) && { no_job: true }),
      ...(takes('new_place', d.newPlace) && { new_place: true }),
      ...(takes('hosts') && { hosts: domainsFrom(d.hosts) }),
      ...(takes('keywords') && { keywords: d.keywords.split('\n').map((k) => k.trim()).filter(Boolean) }),
      ...(takes('patterns', d.patterns.length) && { patterns: d.patterns }),
      ...(takes('classifications') && { classifications: d.classifications as Schemas['AnomalyCondition']['classifications'] }),
      ...(takes('baseline_factor', Number(d.factor)) && { baseline_factor: Number(d.factor) }),
      ...(takes('error_percent', Number(d.errorPercent)) && { error_percent: Number(d.errorPercent) }),
      ...(takes('stop_after_minutes', d.actions.includes('stop') && Number(d.stopAfter)) && { stop_after_minutes: Number(d.stopAfter) }),
      ...(takes('hours') && { from_hour: Number(d.fromHour), to_hour: Number(d.toHour) }),
    },
    window_minutes: signal.max_window_minutes ? Number(d.window) : 60,
    threshold: Number(d.threshold),
    severity: d.severity,
    scope_groups: d.scope,
    exempt_groups: d.exempt,
    actions: d.actions.filter((a) => signal.actions.includes(a)) as Schemas['AnomalyRuleDraft']['actions'],
    cooldown_minutes: Number(d.cooldown),
    enabled: d.enabled,
  }
}

/** A draft kept while the person signed in again, if it still has the form's shape. */
export function keptRule(kept: unknown): RuleDraft | undefined {
  if (typeof kept !== 'object' || kept === null) return undefined
  const shape = draftOfRule(undefined, { id: '', label: '', unit: 'count', fields: [], actions: [], max_window_minutes: 0 })
  const d = kept as Record<string, unknown>
  const same = Object.entries(shape).every(([k, v]) => (Array.isArray(v) ? Array.isArray(d[k]) && (d[k] as unknown[]).every((x) => typeof x === 'string') : typeof d[k] === typeof v))
  return same ? (d as RuleDraft) : undefined
}
