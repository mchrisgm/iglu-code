import type { components } from '../api/schema'

export type CapacityReport = components['schemas']['CapacityReport']
export type CapacityGauge = components['schemas']['CapacityGauge']
export type CapacityQueueItem = components['schemas']['CapacityQueueItem']
export type CapacityEstimate = components['schemas']['CapacityEstimate']
export type Forecast = CapacityReport['forecasts'][number]

const num = (n: number) => Number(n.toFixed(1)).toLocaleString('en-GB')
export const gb = (mb: number) => mb / 1024

/** "8 of 12 cores committed", or "8 cores committed" before the sampler has read the cluster. */
export function committedText(g: CapacityGauge, unit: string, scale = 1): string {
  return g.limit > 0 ? `${num(g.committed / scale)} of ${num(g.limit / scale)} ${unit} committed` : `${num(g.committed / scale)} ${unit} committed`
}

/** "1.5 of 4 in use": what is busy on the cluster's own size. */
export function usedText(g: CapacityGauge, unit: string, scale = 1): string {
  return g.size > 0 ? `${num(g.used / scale)} of ${num(g.size / scale)} ${unit} in use` : 'Not sampled yet'
}

/** "12 running, no cap" or "12 of 50 running". */
export const runningText = (running: number, max: number) => (max > 0 ? `${num(running)} of ${num(max)} running` : `${num(running)} running, no cap`)

const names: Record<Forecast['resource'], string> = { cpu: 'CPU', memory: 'Memory', disk: 'Disk' }

/** "CPU commitment reaches its limit in about 7 days on the last week's trend." */
export function forecastText(f: Forecast): string {
  if (f.days <= 0) return `${names[f.resource]} commitment is at its limit on the last week’s trend.`
  return `${names[f.resource]} commitment reaches its limit in about ${f.days} ${f.days === 1 ? 'day' : 'days'} on the last week’s trend.`
}

const priorities: Record<CapacityQueueItem['priority'], string> = { normal: '', priority_group: 'Priority group', promoted: 'Promoted' }

/** The badge a queue row carries, if any. */
export const priorityLabel = (p: CapacityQueueItem['priority']) => priorities[p]

const actions: Record<CapacityQueueItem['action'], string> = { create: 'New igloo', start: 'Start', resume: 'Resume' }

/** "New igloo · 4 cores · 8 GB". */
export const requestText = (q: CapacityQueueItem) => `${actions[q.action]} · ${num(q.cores)} ${q.cores === 1 ? 'core' : 'cores'} · ${num(gb(q.memory_mb))} GB`

/** The dialog's line beside the sliders: nothing when it starts now, otherwise why it would wait. */
export function estimateText(e: CapacityEstimate): string {
  if (e.admits) return ''
  return `${e.reason ?? 'It would wait for capacity.'} It would wait${e.waiting > 0 ? ` behind ${e.waiting} ${e.waiting === 1 ? 'request' : 'requests'}` : ''}, and starts when there is room.`
}
