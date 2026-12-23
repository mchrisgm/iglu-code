import type { components } from '../api/schema'
import { dateFormat, dayText } from '../time'
import { envOf, line } from './hostingView'
import { durationText } from './liveView'

export type Job = components['schemas']['Job']
export type JobDraft = components['schemas']['JobDraft']
export type JobLimits = components['schemas']['JobLimits']
export type JobRun = components['schemas']['JobRun']
export type JobRunStatus = components['schemas']['JobRunStatus']

/** The work folder every job runs in (spec §23.3). */
export const work = '/home/dev/work'

type Tone = 'running' | 'neutral' | 'info' | 'danger' | 'success'

const states: Record<JobRunStatus, { label: string; tone: Tone }> = {
  queued: { label: 'Waiting', tone: 'info' },
  starting: { label: 'Starting', tone: 'info' },
  running: { label: 'Running', tone: 'running' },
  succeeded: { label: 'Succeeded', tone: 'success' },
  failed: { label: 'Failed', tone: 'danger' },
  timed_out: { label: 'Timed out', tone: 'danger' },
  cancelled: { label: 'Cancelled', tone: 'neutral' },
  skipped: { label: 'Skipped', tone: 'neutral' },
}

/** A run's status in words, with the badge tone that goes with it. */
export const stateOf = (s: JobRunStatus) => states[s]

/** Whether a run waits, starts or runs, so it can be cancelled and the page should look again. */
export const going = (s?: JobRunStatus) => s === 'queued' || s === 'starting' || s === 'running'

/** The cron helper's presets (spec §23.4), and Custom for a line none of them says. */
export const presets = [
  ['hourly', 'Every hour'],
  ['daily', 'Every day'],
  ['weekdays', 'Every weekday'],
  ['weekly', 'Every week'],
  ['monthly', 'Every month'],
  ['custom', 'Custom (cron)'],
] as const
export type Every = (typeof presets)[number][0]
/** When a schedule runs, as the helper's fields hold it. */
export type Timing = { every: Every; time: string; minute: string; weekday: string; monthday: string; cron: string }

export const weekdays = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday']

/** The five-field cron line the helper's fields say. */
export function cronOf(t: Timing): string {
  const [h, m] = t.time.split(':').map(Number)
  const at = `${m || 0} ${h || 0}`
  switch (t.every) {
    case 'hourly':
      return `${Number(t.minute) || 0} * * * *`
    case 'daily':
      return `${at} * * *`
    case 'weekdays':
      return `${at} * * 1-5`
    case 'weekly':
      return `${at} * * ${t.weekday}`
    case 'monthly':
      return `${at} ${t.monthday} * *`
    default:
      return t.cron.trim()
  }
}

const within = (field: string, min: number, max: number) => /^\d{1,2}$/.test(field) && Number(field) >= min && Number(field) <= max

/** The helper's fields for a cron line: a preset where one says the same, else Custom. */
export function timingOf(cron: string): Timing {
  const custom: Timing = { every: 'custom', time: '07:00', minute: '0', weekday: '1', monthday: '1', cron }
  const [minute, hour, monthday, month, weekday, more] = cron.trim().split(/\s+/)
  if (more !== undefined || month !== '*' || !within(minute, 0, 59)) return custom
  if (hour === '*') return monthday === '*' && weekday === '*' ? { ...custom, every: 'hourly', minute: String(Number(minute)) } : custom
  if (!within(hour, 0, 23)) return custom
  const t = { ...custom, time: `${hour.padStart(2, '0')}:${minute.padStart(2, '0')}` }
  if (monthday === '*' && weekday === '*') return { ...t, every: 'daily' }
  if (monthday === '*' && weekday === '1-5') return { ...t, every: 'weekdays' }
  if (monthday === '*' && within(weekday, 0, 7)) return { ...t, every: 'weekly', weekday: String(Number(weekday) % 7) }
  if (weekday === '*' && within(monthday, 1, 31)) return { ...t, every: 'monthly', monthday: String(Number(monthday)) }
  return custom
}

const clock = new Intl.DateTimeFormat(undefined, { hour: 'numeric', minute: '2-digit', timeZone: 'UTC' })
/** A time field's "07:00" as the person's own clock writes it. */
export const clockText = (time: string) => clock.format(new Date(`2026-01-01T${time}Z`))

/** A cron line in words, or the line itself where no preset says it. */
export function scheduleText(cron: string): string {
  const t = timingOf(cron)
  switch (t.every) {
    case 'hourly':
      return t.minute === '0' ? 'Every hour, on the hour' : `Every hour, ${t.minute} ${t.minute === '1' ? 'minute' : 'minutes'} past`
    case 'daily':
      return `Every day at ${clockText(t.time)}`
    case 'weekdays':
      return `Every weekday at ${clockText(t.time)}`
    case 'weekly':
      return `Every ${weekdays[Number(t.weekday)]} at ${clockText(t.time)}`
    case 'monthly':
      return `Day ${t.monthday} of each month at ${clockText(t.time)}`
    default:
      return `Cron ${cron}`
  }
}

/** When a job runs, in words, with the zone its times are in. */
export function whenText(j: Pick<Job, 'cron' | 'tz' | 'enabled'>): string {
  if (!j.cron) return 'Only when you run it'
  return `${scheduleText(j.cron)}, ${j.tz}${j.enabled ? '' : ' (switched off)'}`
}

/** The days a schedule is kept between, or '' for no limit. */
export function daysText(j: Pick<Job, 'starts_on' | 'ends_on'>): string {
  if (j.starts_on && j.ends_on) return `From ${dayText(j.starts_on)} to ${dayText(j.ends_on)}`
  return j.starts_on ? `From ${dayText(j.starts_on)}` : j.ends_on ? `Until ${dayText(j.ends_on)}` : ''
}

/** A moment of a schedule on the clock of its own zone: "Wed 23 Dec, 07:00". */
export function clockIn(tz: string, at: string): string {
  const options: Intl.DateTimeFormatOptions = { weekday: 'short', day: 'numeric', month: 'short', hour: 'numeric', minute: '2-digit' }
  try {
    return new Intl.DateTimeFormat(undefined, { ...options, timeZone: tz }).format(new Date(at))
  } catch {
    return dateFormat(options)(at)
  }
}

export const nextText = (j: Pick<Job, 'next_run_at' | 'tz'>) => (j.next_run_at ? clockIn(j.tz, j.next_run_at) : '')
export const lastText = (j: Job) => (j.last_run ? states[j.last_run.status].label : 'Never run')

/** What a job runs: its command, words with spaces quoted, or its notebook inside the work folder. */
export const commandText = (j: Pick<Job, 'type' | 'argv' | 'notebook'>) => (j.type === 'notebook' ? inWork(j.notebook ?? '') : line(j.argv))

/** A path inside the work folder, as people name it. */
export const inWork = (path: string) => (path.startsWith(`${work}/`) ? path.slice(work.length + 1) : path)

export const afterRuns: Record<string, string> = {
  return_to_previous: 'Return the igloo to how it was',
  keep_running: 'Keep the igloo running',
  save_and_stop: 'Save and stop the igloo',
}

/** What a job notifies of, in words. */
export function notifyText(on: string[]): string {
  if (on.includes('success') && on.includes('failure')) return 'When a run succeeds or fails'
  return on.includes('success') ? 'When a run succeeds' : on.includes('failure') ? 'When a run fails' : 'Never'
}

const triggers: Record<JobRun['trigger'], string> = { manual: 'By hand', schedule: 'By its schedule', api: 'By a program' }

/** How long a run has gone on, or took; '' for one that never started. */
export function ranFor(r: JobRun, now = new Date()): string {
  if (!r.started_at) return ''
  return durationText((new Date(r.ended_at ?? now).getTime() - new Date(r.started_at).getTime()) / 1000)
}

/** A run's facts, one short phrase each. */
export function runWords(r: JobRun, now = new Date()): string[] {
  const took = ranFor(r, now)
  return [triggers[r.trigger], took && `${r.ended_at ? 'Took' : 'Running for'} ${took}`, r.exit_code === undefined ? '' : `Exit code ${r.exit_code}`].filter(Boolean)
}

export type ParamKind = 'text' | 'number' | 'boolean'
export type Param = { name: string; kind: ParamKind; value: string }

/** The job editor's fields. */
export type Form = {
  name: string
  kind: 'command' | 'notebook'
  program: string
  args: string[]
  notebook: string
  params: Param[]
  workdir: string
  env: string
  scheduled: boolean
  timing: Timing
  tz: string
  starts: string
  ends: string
  timeout: string
  concurrency: string
  afterRun: string
  onSuccess: boolean
  onFailure: boolean
  outputs: string
  enabled: boolean
}

/** An empty form with what start fills in, or one filled from a job. */
export function formOf(l: JobLimits, j?: Job, start?: Partial<Form>): Form {
  return {
    name: j?.name ?? '',
    kind: j?.type === 'notebook' ? 'notebook' : 'command',
    program: j?.argv[0] ?? '',
    args: j?.argv.slice(1) ?? [],
    notebook: j?.notebook ?? '',
    params: Object.entries(j?.params ?? {}).map(([name, v]) => ({ name, kind: typeof v === 'number' ? 'number' : typeof v === 'boolean' ? 'boolean' : 'text', value: String(v) })),
    workdir: j?.workdir ?? '',
    env: Object.entries(j?.env ?? {})
      .map(([k, v]) => `${k}=${v}`)
      .join('\n'),
    scheduled: !!j?.cron,
    timing: timingOf(j?.cron || '0 7 * * 1-5'),
    tz: j?.tz || l.tz,
    starts: j?.starts_on ?? '',
    ends: j?.ends_on ?? '',
    timeout: String(j?.timeout_minutes ?? Math.min(60, l.max_hours * 60)),
    concurrency: j?.concurrency ?? 'skip',
    afterRun: j?.after_run ?? 'return_to_previous',
    onSuccess: j?.notify_on.includes('success') ?? false,
    onFailure: j?.notify_on.includes('failure') ?? true,
    outputs: j?.output_files.join('\n') ?? '',
    enabled: j?.enabled ?? true,
    ...start,
  }
}

// A number that is not one becomes null in JSON, which the server refuses by the parameter's name.
const paramValue = (p: Param): unknown => (p.kind === 'number' ? (p.value.trim() === '' ? NaN : Number(p.value)) : p.kind === 'boolean' ? p.value === 'true' : p.value)

/** The draft the API takes for a form. */
export function draftOf(f: Form): JobDraft {
  const notebook = f.kind === 'notebook'
  return {
    name: f.name.trim(),
    type: notebook ? 'notebook' : f.scheduled ? 'scheduled' : 'run_now',
    argv: notebook ? undefined : [f.program.trim(), ...f.args],
    notebook: notebook ? f.notebook.trim() : undefined,
    params: notebook ? (JSON.parse(JSON.stringify(Object.fromEntries(f.params.filter((p) => p.name.trim() !== '').map((p) => [p.name.trim(), paramValue(p)])))) as Record<string, unknown>) : undefined,
    workdir: f.workdir.trim(),
    env: envOf(f.env) ?? {},
    cron: f.scheduled ? cronOf(f.timing) : '',
    tz: f.tz.trim(),
    starts_on: (f.scheduled && f.starts) || undefined,
    ends_on: (f.scheduled && f.ends) || undefined,
    timeout_minutes: Number(f.timeout) || 0,
    concurrency: f.concurrency,
    after_run: f.afterRun,
    notify_on: [...(f.onSuccess ? ['success'] : []), ...(f.onFailure ? ['failure'] : [])],
    output_files: f.outputs
      .split('\n')
      .map((o) => o.trim())
      .filter(Boolean),
    enabled: f.enabled,
  }
}

/** A log's last lines that hold q in any case, how many do, and the count in words. */
export function logView(lines: string[], q: string, max = 5000): { shown: string[]; total: number; words: string } {
  const needle = q.trim().toLowerCase()
  const found = needle ? lines.filter((l) => l.toLowerCase().includes(needle)) : lines
  const n = found.length
  const of = needle ? ' that match' : ''
  const words = n > max ? `The last ${max} of ${n} lines${of}` : needle ? (n === 0 ? 'No line matches' : n === 1 ? '1 line matches' : `${n} lines match`) : n === 1 ? '1 line' : `${n} lines`
  return { shown: found.slice(-max), total: n, words }
}

/** The job an editor's Run now link names (spec §12.20), or why it cannot run. */
export function jobTarget(id: string, jobs: Job[], limits: JobLimits): Job | string {
  if (limits.jobs === 'off') return limits.why ?? 'Jobs are off here.'
  return jobs.find((j) => j.id === id) ?? 'This igloo has no such job any more.'
}
