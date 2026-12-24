import type { components } from '../api/schema'
import { dayText } from '../time'

type Schemas = components['schemas']
export type UsageReport = Schemas['UsageReport']
export type UsageRow = Schemas['UsageRow']
export type UsageCost = Schemas['UsageCost']
export type MyUsage = Schemas['MyUsage']
export type BudgetStatus = Schemas['BudgetStatus']
export type CostEstimate = Schemas['CostEstimate']
export type GroupBudget = Schemas['GroupBudget']
export type BudgetTopUp = Schemas['BudgetTopUp']
export type UsageRates = Schemas['UsageRates']
export type UsageRatesDraft = Schemas['UsageRatesDraft']

/** "£12.40"; usage from before the first rates has no currency, and so no price. */
export const money = (n: number, currency: string) => (currency ? new Intl.NumberFormat('en-GB', { style: 'currency', currency }).format(n) : 'No price')

/** For above a bar, where pence stop mattering at a hundred and a phone has room for six characters. */
export const shortMoney = (n: number, currency: string) =>
  n < 100 || !currency
    ? money(n, currency)
    : new Intl.NumberFormat('en-GB', { style: 'currency', currency, ...(n < 10_000 ? { maximumFractionDigits: 0 } : { notation: 'compact', maximumFractionDigits: 1 }) }).format(n)

/** A typed amount, to the penny: null for an empty field, undefined for one that is not an amount. */
export function parseMoney(typed: string): number | null | undefined {
  const text = typed.trim().replaceAll(',', '')
  if (!text) return null
  const n = Number(text)
  return /^\d+(\.\d{1,2})?$/.test(text) && n <= 1e9 ? n : undefined
}

const plural = new Intl.PluralRules('en')
const counted = (n: number, one: string) => `${n} ${plural.select(n) === 'one' ? one : `${one}s`}`

/** The dialog's cost line (spec §14.3): always said to be an estimate. */
export const estimateLine = (e: CostEstimate) =>
  `Estimate: about ${money(e.monthly, e.currency)} a month, running ${counted(e.hours_per_day, 'hour')} a day for ${counted(e.days, 'day')} at today’s rates.`

/** How a team's budget stands, by how much is used and never by amount (spec §14.4). */
export const budgetLine = (b: BudgetStatus) =>
  b.blocks_starts
    ? `Your team ${b.group.name}’s budget for ${b.month_name} is used up. Ask your group owner.`
    : `Your team ${b.group.name} has used ${b.percent}% of ${b.month_name}’s budget.`

/** Whether a budget stops the person's starts for the rest of the month. */
export const blocked = (budgets: BudgetStatus[] = []) => budgets.some((b) => b.blocks_starts)

const at = (month: string, add: number, day: number) => {
  const [y, m] = month.split('-').map(Number)
  return new Date(Date.UTC(y, m - 1 + add, day)).toISOString()
}

/** The month and the n before it, "2026-12", oldest first. */
export const monthsBack = (month: string, n: number) => Array.from({ length: n + 1 }, (_, i) => at(month, i - n, 1).slice(0, 7))

/** A month's first and last day. */
export const monthSpan = (month: string) => ({ from: `${month}-01`, to: at(month, 1, 0).slice(0, 10) })

const long = new Intl.DateTimeFormat('en-GB', { month: 'long', year: 'numeric', timeZone: 'UTC' })
const short = new Intl.DateTimeFormat('en-GB', { month: 'short', timeZone: 'UTC' })
export const monthName = (month: string) => long.format(new Date(`${month}-01T00:00:00Z`))
export const shortMonth = (month: string) => short.format(new Date(`${month}-01T00:00:00Z`))

/** What is charged for, in the order the rates list it. */
export const parts: { key: Exclude<keyof UsageCost, 'total'>; label: string }[] = [
  { key: 'cpu', label: 'Cores' },
  { key: 'memory', label: 'Memory' },
  { key: 'gpu', label: 'GPUs' },
  { key: 'windows', label: 'Windows VMs' },
  { key: 'disk', label: 'Disk' },
  { key: 'snapshots', label: 'Save points and published sites' },
  { key: 'archive', label: 'Archives' },
  { key: 'backups', label: 'Backups' },
  { key: 'egress', label: 'Network traffic' },
  { key: 'ai', label: 'AI requests' },
]

/** Where a cost went, the dearest first. */
export const breakdown = (cost: UsageCost) =>
  parts
    .map(({ key, label }) => ({ key, label, amount: cost[key] }))
    .filter((p) => p.amount > 0)
    .sort((a, b) => b.amount - a.amount)

export type MonthCost = { month: string; currency: string; cost: UsageCost }

const nothing = { ...Object.fromEntries(parts.map((p) => [p.key, 0])), total: 0 } as UsageCost

/** A report by month as one cost for each month asked for. A month has one currency (D-628); its hours before the first rates have none. */
export function perMonth(rows: UsageRow[], months: string[]): MonthCost[] {
  const latest = rows.filter((r) => r.currency).at(-1)?.currency ?? ''
  return months.map((month) => {
    const used = rows.filter((r) => r.key === month)
    const priced = used.find((r) => r.currency)
    return { month, currency: priced?.currency ?? (used.length > 0 ? '' : latest), cost: priced?.cost ?? nothing }
  })
}

export type UsageQuery = Partial<Record<'scope' | 'from' | 'to' | 'user' | 'group' | 'igloo' | 'cost_centre' | 'template', string>>

const query = (q: Record<string, string | undefined>) => new URLSearchParams(Object.entries(q).filter((e): e is [string, string] => !!e[1])).toString()

export const reportPath = (q: UsageQuery, by: string) => `/api/usage?${query({ ...q, group_by: by })}`

/** The file of what a report shows: a row per person, cost centre and month, or per igloo and hour. */
export const exportPath = (q: UsageQuery, detail: 'month' | 'hour') => `/api/usage/export?${query({ ...q, detail })}`

/** The periods a report offers: each of the last 12 months, and spans up to this month. */
export const periods = (month: string) => [
  ...monthsBack(month, 11)
    .reverse()
    .map((m) => ({ value: m, label: m === month ? `${monthName(m)}, so far` : monthName(m) })),
  ...[3, 6, 12].map((n) => ({ value: `last-${n}`, label: `Last ${n} months` })),
]

/** The days a period covers; this month for one it does not know. */
export function spanOf(period: string, month: string) {
  const last = /^last-(3|6|12)$/.exec(period)
  if (last) return { from: `${monthsBack(month, Number(last[1]) - 1)[0]}-01`, to: monthSpan(month).to }
  return monthSpan(/^\d{4}-(0[1-9]|1[0-2])$/.test(period) ? period : month)
}

export type Dimension = 'cost_centre' | 'group' | 'user' | 'igloo' | 'template' | 'month' | 'day'

/** What a report adds up by, and what opening one of its rows shows next (spec §14.5: drill-down). */
export const dimensions: { by: Dimension; label: string; next?: Dimension }[] = [
  { by: 'cost_centre', label: 'Cost centre', next: 'group' },
  { by: 'group', label: 'Team', next: 'user' },
  { by: 'user', label: 'Person', next: 'igloo' },
  { by: 'igloo', label: 'Igloo', next: 'day' },
  { by: 'template', label: 'Template', next: 'igloo' },
  { by: 'month', label: 'Month', next: 'cost_centre' },
  { by: 'day', label: 'Day' },
]

/** The address of a row's own report, from the one it is in; undefined where there is nothing further. */
export function drill(from: URLSearchParams, by: string, key: string): string | undefined {
  const next = dimensions.find((d) => d.by === by)?.next
  if (!next || !key) return undefined
  const to = new URLSearchParams(from)
  to.set('by', next)
  to.set(by === 'month' ? 'period' : by, key)
  return to.toString()
}

const gone: Record<string, [none: string, deleted: string]> = { group: ['Billed to no team', 'Deleted group'], user: ['Nobody', 'Deleted account'], cost_centre: ['No cost centre', ''] }

export function rowName(by: string, r: UsageRow): string {
  if (by === 'month') return monthName(r.key)
  if (by === 'day') return dayText(r.key)
  if (r.label) return r.label
  const [none, deleted] = gone[by] ?? ['', '']
  return r.key ? deleted || r.key : none
}

const measures: { key: keyof UsageRow['used']; busy?: keyof UsageRow['used']; one: string; many: string }[] = [
  { key: 'core_hours', busy: 'core_hours_used', one: 'core hour', many: 'core hours' },
  { key: 'memory_gb_hours', busy: 'memory_gb_hours_used', one: 'GB hour of memory', many: 'GB hours of memory' },
  { key: 'gpu_hours', one: 'GPU hour', many: 'GPU hours' },
  { key: 'windows_vm_hours', one: 'Windows VM hour', many: 'Windows VM hours' },
  { key: 'disk_gb_hours', one: 'GB hour of disk', many: 'GB hours of disk' },
  { key: 'egress_gb', one: 'GB of traffic', many: 'GB of traffic' },
  { key: 'ai_requests', one: 'AI request', many: 'AI requests' },
  { key: 'job_hours', one: 'job hour', many: 'job hours' },
]

/** What was used, in words, without what rounds to nothing: what an igloo was given, and how much of it was in use. */
export const usedText = (used: UsageRow['used']) =>
  measures.flatMap(({ key, busy, one, many }) => {
    const [n, inUse] = [used[key], busy ? used[busy] : 0].map((v) => Number(v.toFixed(1)))
    return n > 0 ? [`${n.toLocaleString('en-GB')} ${n === 1 ? one : many}${inUse > 0 ? ` (${inUse.toLocaleString('en-GB')} in use)` : ''}`] : []
  })

/** "£560.00 of £800.00, 70%", with the month's top-ups in the budget. */
export const spentText = (b: Pick<GroupBudget, 'amount' | 'topped_up' | 'spent' | 'currency' | 'percent'>) =>
  b.amount === undefined ? `${money(b.spent, b.currency)}, no budget` : `${money(b.spent, b.currency)} of ${money(b.amount + b.topped_up, b.currency)}, ${b.percent}%`

/** Alert levels as typed, "50, 80, 100": in order, once each; none for the usual ones, undefined for what is not a percentage from 1 to 200. */
export function parseThresholds(typed: string): number[] | undefined {
  const words = typed.split(/[\s,%]+/).filter(Boolean)
  if (words.some((w) => !/^\d{1,3}$/.test(w) || Number(w) < 1 || Number(w) > 200)) return undefined
  return [...new Set(words.map(Number))].sort((a, b) => a - b)
}

/** The month's chargeback as a page to print, for one cost centre or every one. */
export const statementPath = (month: string, cost_centre?: string) => `/api/admin/chargeback?${query({ month, cost_centre, format: 'html' })}`

type PriceKey = 'per_vcpu_hour_running' | 'per_gb_ram_hour_running' | 'per_gb_day_disk' | 'per_gb_day_snapshot' | 'per_gb_day_archive' | 'per_gb_day_backup' | 'per_gb_egress' | 'per_windows_vm_hour'

/** The prices a set of rates has one of each of (spec §14.3). */
export const prices: { key: PriceKey; label: string }[] = [
  { key: 'per_vcpu_hour_running', label: 'Core, per hour running' },
  { key: 'per_gb_ram_hour_running', label: 'GB of memory, per hour running' },
  { key: 'per_gb_day_disk', label: 'GB of disk, per day' },
  { key: 'per_gb_day_snapshot', label: 'GB of save points, per day' },
  { key: 'per_gb_day_archive', label: 'GB archived, per day' },
  { key: 'per_gb_day_backup', label: 'GB of backups, per day' },
  { key: 'per_gb_egress', label: 'GB of traffic' },
  { key: 'per_windows_vm_hour', label: 'Windows VM, per hour' },
]

const price = (n: number, currency: string) => new Intl.NumberFormat('en-GB', { style: 'currency', currency, maximumFractionDigits: 6 }).format(n)

/** What a set of rates charges for, leaving out what is free. */
export function priceText(r: UsageRatesDraft): { label: string; price: string }[] {
  const named = (word: string, by: Record<string, number> = {}) => Object.entries(by).map(([name, n]): [string, number] => [`${word}, ${name}`, n])
  const all = [...prices.map((p): [string, number] => [p.label, r[p.key] ?? 0]), ...named('GPU, per hour', r.per_gpu_hour), ...named('AI request', r.per_ai_request)]
  const charged = all.filter(([, n]) => n > 0).map(([label, n]) => ({ label, price: price(n, r.currency) }))
  return charged.length > 0 ? charged : [{ label: 'Everything', price: 'Free' }]
}

export const rateState = (r: UsageRates, now: Date) => (r.in_force ? 'In force' : new Date(r.effective_from) > now ? 'To come' : 'Over')

type NamedPrice = { name: string; price: string }
export type RatesForm = { from: string; currency: string; basis: UsageRatesDraft['basis']; prices: Partial<Record<PriceKey, string>>; ai: NamedPrice[]; gpu: NamedPrice[] }

/** The form for new rates, filled in from those in force. */
export function formOfRates(r?: UsageRates): RatesForm {
  const rows = (by: Record<string, number> = {}) => Object.entries(by).map(([name, n]) => ({ name, price: String(n) }))
  return {
    from: '',
    currency: r?.currency ?? 'GBP',
    basis: r?.basis ?? 'allocated',
    prices: Object.fromEntries(prices.flatMap(({ key }) => (r?.[key] ? [[key, String(r[key])]] : []))),
    ai: rows(r?.per_ai_request),
    gpu: rows(r?.per_gpu_hour),
  }
}

const texts = (v: unknown, ...keys: string[]) => !!v && typeof v === 'object' && keys.every((k) => typeof (v as Record<string, unknown>)[k] === 'string')

/** A form for new rates put away to sign in again, or undefined for anything else. */
export function keptRates(v: unknown): RatesForm | undefined {
  const f = v as RatesForm
  const named = (rows: unknown) => Array.isArray(rows) && rows.every((r) => texts(r, 'name', 'price'))
  return texts(v, 'from', 'currency', 'basis') && f.prices && texts(f.prices, ...Object.keys(f.prices)) && named(f.ai) && named(f.gpu) ? f : undefined
}

/** What was typed for a budget (its amount and alert levels) or a top-up (its amount and reason), put away in the same way. */
export type BudgetWork = { doing: 'set' | 'ask'; first: string; second: string; /** The budget it was made from. */ version?: number }
export const keptBudget = (v: unknown): BudgetWork | undefined => (texts(v, 'doing', 'first', 'second') && ['set', 'ask'].includes((v as BudgetWork).doing) ? (v as BudgetWork) : undefined)

const asPrice = (typed: string) => {
  const n = Number(typed.trim())
  return /^\d*\.?\d+$/.test(typed.trim()) && n <= 1e6 ? n : undefined
}

/** The rates a form holds, or what is wrong with it by field. `at` reads a time on the firm's clock. */
export function draftOfRates(f: RatesForm, at: (typed: string) => string | undefined): { draft?: UsageRatesDraft; wrong: Record<string, string> } {
  const wrong: Record<string, string> = {}
  const draft: UsageRatesDraft = { currency: f.currency.trim(), basis: f.basis }
  if (f.from) {
    draft.effective_from = at(f.from)
    if (!draft.effective_from || !f.from.slice(0, 16).endsWith(':00')) wrong.effective_from = 'Choose a full hour, such as 00:00'
  }
  if (!/^[A-Z]{3}$/.test(draft.currency)) wrong.currency = 'Three capital letters, such as GBP'
  for (const { key } of prices) {
    const typed = f.prices[key]?.trim()
    if (!typed) continue
    draft[key] = asPrice(typed)
    if (draft[key] === undefined) wrong[key] = 'A price from 0 to 1,000,000'
  }
  const named = (field: 'per_ai_request' | 'per_gpu_hour', rows: NamedPrice[]) => {
    const names = rows.map((r) => r.name.trim())
    if (names.some((n) => !n) || new Set(names).size < names.length || rows.some((r) => asPrice(r.price) === undefined)) wrong[field] = 'Give each a name of its own and a price from 0 to 1,000,000'
    draft[field] = Object.fromEntries(rows.map((r) => [r.name.trim(), asPrice(r.price) ?? 0]))
  }
  named('per_ai_request', f.ai)
  named('per_gpu_hour', f.gpu)
  return Object.keys(wrong).length > 0 ? { wrong } : { draft, wrong }
}
