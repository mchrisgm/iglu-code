import type { components } from '../api/schema'

export type GroupQuota = components['schemas']['GroupQuota']
export type QuotaLimits = components['schemas']['QuotaLimits']
export type QuotaUsage = components['schemas']['QuotaUsage']
export type QuotaUsagePoint = components['schemas']['QuotaUsagePoint']
export type TeamIgloos = components['schemas']['TeamIgloos']
export type TeamIgloo = components['schemas']['TeamIgloo']
export type LimitKey = keyof QuotaLimits

type Limit = { key: LimitKey; label: string; unit: string; used?: (u: QuotaUsage) => number }

/** Every pooled limit (spec §5.8), in the order the group page shows them. Team templates are not counted yet. */
export const limits: Limit[] = [
  { key: 'running_cores', label: 'Running cores', unit: 'cores', used: (u) => u.running_cores },
  { key: 'running_memory_gb', label: 'Running memory', unit: 'GB', used: (u) => u.running_memory_gb },
  { key: 'running_igloos', label: 'Running igloos', unit: 'igloos', used: (u) => u.running_igloos },
  { key: 'total_disk_gb', label: 'Disk', unit: 'GB', used: (u) => u.total_disk_gb },
  { key: 'gpus', label: 'GPUs', unit: 'GPUs', used: (u) => u.gpus },
  { key: 'team_templates', label: 'Team templates', unit: 'templates' },
  { key: 'sites', label: 'Hosted sites', unit: 'sites', used: (u) => u.sites },
]

const num = (n: number) => Number(n.toFixed(1)).toLocaleString('en-GB')

/** "48 of 64 cores", "12 cores, no limit", or "No limit" for what is not counted yet. */
export function useText(used: number | undefined, limit: number | null | undefined, unit: string): string {
  const has = limit !== null && limit !== undefined
  if (used === undefined) return has ? `Limit ${num(limit)} ${unit}` : 'No limit'
  return has ? `${num(used)} of ${num(limit)} ${unit}` : `${num(used)} ${unit}, no limit`
}

/** How full a bar is, from 0 to 1; a limit of 0 is full once anything uses it. */
export function fill(used: number, limit: number): number {
  if (limit <= 0) return used > 0 ? 1 : 0
  return Math.min(1, used / limit)
}

/** Nearly full: the 90% the owners' warning uses. */
export const nearlyFull = (used: number, limit: number) => fill(used, limit) >= 0.9

/** A limit typed in the form: empty is no limit, a whole number from 0 to 1,000,000 is the limit, anything else is undefined. */
export function parseLimit(typed: string): number | null | undefined {
  const t = typed.trim()
  if (t === '') return null
  if (!/^\d{1,7}$/.test(t)) return undefined
  const n = Number(t)
  return n <= 1_000_000 ? n : undefined
}

/** "In use", "Idle 12 min", "Idle 3 h 5 min". */
export function idleText(minutes: number): string {
  if (minutes < 5) return 'In use'
  const h = Math.floor(minutes / 60)
  const m = minutes % 60
  if (h === 0) return `Idle ${m} min`
  return m === 0 ? `Idle ${h} h` : `Idle ${h} h ${m} min`
}

/** The new-igloo dialog's line beside the sliders: "Team: 48 of 64 cores in use · Quant Developers". */
export function teamLine(team: { group: { name: string }; cores_used: number; cores_limit: number }): string {
  return `Team: ${num(team.cores_used)} of ${num(team.cores_limit)} cores in use · ${team.group.name}`
}

/** A short list of the limits set, for the settings list: "64 cores · 256 GB memory", or "No limits". */
export function limitsSummary(q: QuotaLimits): string {
  const set = limits.filter((l) => q[l.key] !== null && q[l.key] !== undefined).map((l) => `${num(q[l.key]!)} ${l.unit === 'GB' ? `GB ${l.key === 'total_disk_gb' ? 'disk' : 'memory'}` : l.unit}`)
  return set.length === 0 ? 'No limits' : set.join(' · ')
}
