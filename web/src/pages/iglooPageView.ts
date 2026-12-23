import type { components } from '../api/schema'
import type { ChartSeries } from '../components'

export type GraphPoint = components['schemas']['GraphPoint']
export type Timeframe = components['schemas']['IglooGraphs']['timeframe']
export type TimelineEvent = components['schemas']['TimelineEvent']
export type DiskUsage = components['schemas']['DiskUsage']

const units = ['B', 'KB', 'MB', 'GB', 'TB']

/** "1.5 GB": binary multiples, as the igloo's own size is given. */
export function bytesText(n: number): string {
  let i = 0
  while (n >= 1024 && i < units.length - 1) {
    n /= 1024
    i++
  }
  return `${i === 0 ? Math.round(n) : Number(n.toFixed(n < 10 ? 1 : 0))} ${units[i]}`
}

export const rateText = (n: number) => `${bytesText(n)}/s`
export const percentText = (share: number) => `${Math.round(share * 100)}%`

export type ChartData = { title: string; series: ChartSeries[]; max: number; format: (n: number) => string }

const last = (values: (number | null)[]) => [...values].reverse().find((v) => v !== null) ?? null

/**
 * The four charts of spec §19.3, and the GPU's where there is one. The scale tops out at the igloo's own limit
 * where there is one (all its cores, its memory, its disk), so a full chart
 * means a full igloo. A saved igloo has only its disk.
 */
export function charts(points: GraphPoint[], storageOnly: boolean): ChartData[] {
  const of = (pick: (p: GraphPoint) => number | null) => points.map(pick)
  const disk: ChartData = { title: 'Disk', series: [{ name: 'Used', values: of((p) => p.disk) }], max: last(of((p) => p.diskMax)) ?? 0, format: bytesText }
  if (storageOnly) return [disk]
  const netIn = of((p) => p.netIn), netOut = of((p) => p.netOut)
  return [
    { title: 'CPU', series: [{ name: 'In use', values: of((p) => p.cpu) }], max: 1, format: percentText },
    { title: 'Memory', series: [{ name: 'In use', values: of((p) => p.memory) }], max: last(of((p) => p.memoryMax)) ?? 0, format: bytesText },
    disk,
    { title: 'Network', series: [{ name: 'In', values: netIn }, { name: 'Out', values: netOut }], max: 0, format: rateText },
    ...gpuChart(points.map((p) => p.gpu), points.map((p) => p.gpuMemory)),
  ]
}

const actions: Record<string, string> = {
  start: 'Start',
  stop: 'Stop',
  restart: 'Restart',
  finish: 'Finish work',
  park: 'Park',
  autosave: 'Autosave',
  snapshot: 'Save point',
  'save_point.delete': 'Deleting a save point',
  restore: 'Restore',
  reset: 'Reset',
  clone: 'Clone',
  copy: 'Duplicate',
  export: 'Full export',
  pr_update: 'Update from the pull request',
  delete: 'Delete',
  archive: 'Archive',
  archive_tidy: 'Cleaning up after a failed resume',
  'runtime.upgrade': 'Language upgrade',
  move_off: 'Move to another server',
  transfer: 'Transfer',
}
const actionText = (name = '') => actions[name] ?? name

/** One timeline entry as a sentence a person reads at a glance. */
export function eventText(e: TimelineEvent): string {
  const by = e.by ? ` by ${e.by}` : ''
  const why = e.error ? `: ${e.error}` : ''
  switch (e.kind) {
    case 'created':
      return 'Created'
    case 'action.done':
      return `${actionText(e.action)} finished`
    case 'action.failed':
      return `${actionText(e.action)} failed${why}`
    case 'provision.failed':
      return `Setting up failed${why}`
    case 'agent.enrolled':
      return 'Iglu connected to the igloo'
    case 'settings.edited':
      return `Settings changed${by}${e.keys?.length ? `: ${e.keys.join(', ')}` : ''}`
    case 'reconcile.fixed':
      return `Iglu put something right${e.what ? `: ${e.what}` : ''}`
    case 'clone.done':
      return `Cloned ${e.repo ?? 'a repository'}`
    case 'clone.failed':
      return `Couldn’t clone ${e.repo ?? 'a repository'}${why}`
    case 'recovery.error':
      return `Recovery after a restart of Iglu went wrong${why}`
    case 'placement':
      return `Placed on ${e.what ?? 'a node'}`
    case 'settings.imported':
      return 'Brought in editor settings'
    case 'settings.extensions':
      return extensionsText(e)
    case 'settings.not_saved':
      return `Couldn’t save editor settings${why}`
    case 'settings.failed':
      return `Couldn’t bring in editor settings${why}`
    case 'dotfiles.applied':
      return `Applied dotfiles from ${e.repo ?? 'a repository'}: ${e.script ? `ran ${e.script}` : e.linked?.length ? `linked ${e.linked.join(', ')}` : 'nothing to link'}`
    case 'dotfiles.failed':
      return `Couldn’t apply dotfiles${e.repo ? ` from ${e.repo}` : ''}${why}`
    case 'alert.raised':
      return `Alert: ${e.what ?? 'something unusual'}${why}`
    case 'setup.step_ended':
      return stepText(e, why)
    case 'setup.done':
      return `Finished the setup ${e.repo ?? 'a repository'} asks for`
    case 'setup.extensions':
      return extensionsText(e)
    case 'transfer.offered':
      return `Offered to someone else${by}`
    case 'transfer.accepted':
      return `Handed over${e.by ? ` to ${e.by}` : ''}`
    case 'transfer.declined':
      return `The offer was declined${by}`
    case 'transfer.withdrawn':
      return `The offer was withdrawn${by}`
    case 'transfer.expired':
      return 'The offer to someone else ran out'
    case 'template.requested':
      return `Saving as the team template ${e.what ?? ''} asked for${by}`
    case 'template.published':
      return `The team template ${e.what ?? 'made of it'} was published`
    case 'moved':
      return `Moved from ${e.what ?? 'one node to another'}`
    default:
      return `${actionText(e.kind.slice('action.'.length))} asked for${by}`
  }
}

/** How one of a repository's setup steps went (spec §11.1). */
function stepText(e: TimelineEvent, why: string): string {
  const step = `Setup step ${e.step ?? ''}`.trim()
  if (e.result === 'succeeded') return `${step} finished`
  return `${step} ${e.result === 'timed_out' ? 'ran out of time' : e.result === 'cancelled' ? 'was stopped' : 'failed'}${why}`
}

/** What became of the editor extensions the person, or a repository, wants in this igloo (spec §26.1, §11.1). */
function extensionsText(e: TimelineEvent): string {
  const parts = []
  if (e.installed?.length) parts.push(`Installed editor extensions: ${e.installed.join(', ')}.`)
  if (e.skipped?.length) parts.push(`Skipped by policy: ${e.skipped.join(', ')}.`)
  if (e.not_installed?.length) parts.push(`Couldn’t install ${e.not_installed.map((x) => `${x.id} (${x.error})`).join(', ')}.`)
  return parts.join(' ') || 'Editor extensions are up to date'
}

/** Failures stand out in the list. */
export const eventFailed = (e: TimelineEvent) => e.kind.endsWith('failed') || e.kind === 'recovery.error' || e.kind === 'alert.raised' || e.kind === 'settings.not_saved' || !!e.not_installed?.length || (e.kind === 'setup.step_ended' && e.result !== 'succeeded')

/** The "clean up" hint of spec §19.3: name the biggest folder, say what to do. */
export function cleanupHint(usage: DiskUsage): string {
  const [top] = usage.folders
  if (!top) return ''
  return `${top.name} is the largest folder, at ${bytesText(top.bytes)}. Delete what you no longer need there, or keep large data on a network drive, to free space.`
}

/** The igloo's GPUs: how much of the time they work, and how full their memory is. No chart without one, and no line where the driver does not say, as for a slice (spec §12.17). */
function gpuChart(use: (number | null | undefined)[], memory: (number | null | undefined)[]): ChartData[] {
  const series = [{ name: 'Busy', values: use }, { name: 'Memory', values: memory }].filter((s) => s.values.some((v) => v != null)).map((s) => ({ ...s, values: s.values.map((v) => v ?? null) }))
  return series.length ? [{ title: 'GPU', series, max: 1, format: percentText }] : []
}

export type StatsSample = components['schemas']['IglooStatsSample']

/** Samples the drawer keeps: 5 minutes at one every 5 seconds. */
export const samplesKept = 60

/** The drawer's 5-second charts (spec §19.5): CPU, memory, network and disk I/O, and the GPU where there is one. */
export function liveCharts(samples: StatsSample[]): ChartData[] {
  const of = (pick: (s: StatsSample) => number) => samples.map(pick)
  const memoryMax = samples.at(-1)?.memory_max ?? 0
  return [
    { title: 'CPU', series: [{ name: 'In use', values: of((s) => s.cpu) }], max: 1, format: percentText },
    { title: 'Memory', series: [{ name: 'In use', values: of((s) => s.memory) }], max: memoryMax, format: bytesText },
    { title: 'Network', series: [{ name: 'In', values: of((s) => s.net_in) }, { name: 'Out', values: of((s) => s.net_out) }], max: 0, format: rateText },
    { title: 'Disk I/O', series: [{ name: 'Read', values: of((s) => s.disk_read) }, { name: 'Write', values: of((s) => s.disk_write) }], max: 0, format: rateText },
    ...gpuChart(samples.map((s) => s.gpu?.use), samples.map((s) => s.gpu && s.gpu.memory / (s.gpu.memory_max || 1))),
  ]
}

/** Iglu clones with the owner's own access, so only they clone, into a running igloo (spec §10). */
export const canClone = (status: string, owner: boolean) => owner && status === 'running'
