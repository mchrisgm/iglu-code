import type { components } from '../api/schema'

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

/** For above a bar, where pence stop mattering at a hundred. */
export const shortMoney = (n: number, currency: string) =>
  n < 100 || !currency ? money(n, currency) : new Intl.NumberFormat('en-GB', { style: 'currency', currency, maximumFractionDigits: 0 }).format(n)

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

/** The first and last day of the calendar quarter a month is in. */
export function quarterSpan(month: string) {
  const first = at(month, -((Number(month.slice(5)) - 1) % 3), 1).slice(0, 7)
  return { from: `${first}-01`, to: at(first, 3, 0).slice(0, 10) }
}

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
    const priced = rows.find((r) => r.key === month && r.currency)
    return { month, currency: priced?.currency ?? latest, cost: priced?.cost ?? nothing }
  })
}

export type UsageQuery = Partial<Record<'scope' | 'from' | 'to' | 'user' | 'group' | 'igloo' | 'cost_centre' | 'template', string>>

const query = (q: Record<string, string | undefined>) => new URLSearchParams(Object.entries(q).filter((e): e is [string, string] => !!e[1])).toString()

export const reportPath = (q: UsageQuery, by: string) => `/api/usage?${query({ ...q, group_by: by })}`

/** The file of what a report shows: a row per person, cost centre and month, or per igloo and hour. */
export const exportPath = (q: UsageQuery, detail: 'month' | 'hour') => `/api/usage/export?${query({ ...q, detail })}`
