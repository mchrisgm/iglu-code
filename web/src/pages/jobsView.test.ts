import { describe, expect, it } from 'vitest'
import { clockText, commandText, cronOf, draftOf, formOf, jobTarget, lastText, logView, nextText, ranFor, runWords, scheduleText, timingOf, whenText, type Job, type JobLimits, type JobRun } from './jobsView'

const limits: JobLimits = { jobs: 'scheduled', max_concurrent: 2, max_hours: 8, max_schedules: 5, schedules: 1, tz: 'Europe/London' }
const job = {
  id: 'j', igloo_id: 'i', owner_id: 'o', name: 'Nightly risk report', type: 'scheduled', argv: ['python', 'risk report.py', '--date=today'], params: {}, workdir: '/home/dev/work/risk', env: { MODE: 'full=1' },
  cron: '0 7 * * 1-5', tz: 'Europe/London', starts_on: '2026-12-01', timeout_minutes: 90, concurrency: 'queue', after_run: 'save_and_stop', notify_on: ['failure'], output_files: ['out/*.csv'], enabled: true,
  created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:00:00Z',
} as Job

describe('the cron helper', () => {
  it('writes each preset as cron and reads it back', () => {
    const at = { every: 'weekdays', time: '07:30', minute: '0', weekday: '1', monthday: '1', cron: '' } as const
    expect(cronOf(at)).toBe('30 7 * * 1-5')
    expect(cronOf({ ...at, every: 'daily' })).toBe('30 7 * * *')
    expect(cronOf({ ...at, every: 'weekly', weekday: '5' })).toBe('30 7 * * 5')
    expect(cronOf({ ...at, every: 'monthly', monthday: '15' })).toBe('30 7 15 * *')
    expect(cronOf({ ...at, every: 'hourly', minute: '5' })).toBe('5 * * * *')
    expect(cronOf({ ...at, every: 'custom', cron: ' */10 9-17 * * 1-5 ' })).toBe('*/10 9-17 * * 1-5')
    for (const every of ['hourly', 'daily', 'weekdays', 'weekly', 'monthly'] as const) expect(timingOf(cronOf({ ...at, every }))).toMatchObject({ every })
    expect(timingOf('30 7 15 * *')).toMatchObject({ time: '07:30', monthday: '15' })
  })
  it('keeps what no preset says as cron', () => {
    for (const cron of ['*/10 9-17 * * 1-5', '0 7 * 1 *', '0 7 1 * 1', '0 7,19 * * *', '99 7 * * *', '0 7 * * 8', 'nonsense']) expect(timingOf(cron)).toMatchObject({ every: 'custom', cron })
  })
  it('says a schedule in words', () => {
    expect(scheduleText('0 7 * * 1-5')).toBe(`Every weekday at ${clockText('07:00')}`)
    expect(scheduleText('30 18 * * *')).toBe(`Every day at ${clockText('18:30')}`)
    expect(scheduleText('0 6 * * 0')).toBe(`Every Sunday at ${clockText('06:00')}`)
    expect(scheduleText('0 6 * * 7')).toBe(`Every Sunday at ${clockText('06:00')}`)
    expect(scheduleText('0 6 31 * *')).toBe(`Day 31 of each month at ${clockText('06:00')}`)
    expect(scheduleText('0 * * * *')).toBe('Every hour, on the hour')
    expect(scheduleText('5 * * * *')).toBe('Every hour, 5 minutes past')
    expect(scheduleText('*/10 9-17 * * 1-5')).toBe('Cron */10 9-17 * * 1-5')
  })
  it('says when a job runs, with its time zone', () => {
    expect(whenText(job)).toBe(`Every weekday at ${clockText('07:00')}, Europe/London`)
    expect(whenText({ ...job, enabled: false })).toBe(`Every weekday at ${clockText('07:00')}, Europe/London (switched off)`)
    expect(whenText({ ...job, cron: '' })).toBe('Only when you run it')
  })
})

describe('the job form', () => {
  it('fills from a job and gives the same job back', () => {
    expect(draftOf(formOf(limits, job))).toEqual({
      name: job.name, type: 'scheduled', argv: job.argv, notebook: undefined, params: undefined, workdir: '/home/dev/work/risk', env: { MODE: 'full=1' }, cron: '0 7 * * 1-5', tz: 'Europe/London',
      starts_on: '2026-12-01', ends_on: undefined, timeout_minutes: 90, concurrency: 'queue', after_run: 'save_and_stop', notify_on: ['failure'], output_files: ['out/*.csv'], enabled: true,
    })
  })
  it('makes a new job from the program and its arguments, with no schedule', () => {
    const f = { ...formOf(limits), name: ' Load ', program: ' python ', args: ['load.py', '', 'two words'] }
    const d = draftOf(f)
    expect(d).toMatchObject({ name: 'Load', type: 'run_now', argv: ['python', 'load.py', '', 'two words'], cron: '', timeout_minutes: 60, after_run: 'return_to_previous', notify_on: ['failure'] })
    expect(draftOf({ ...f, scheduled: true })).toMatchObject({ type: 'scheduled', cron: '0 7 * * 1-5', tz: 'Europe/London' })
    expect(formOf({ ...limits, max_hours: 0.5 }).timeout).toBe('30')
  })
  it('sends a notebook with typed parameters, and a schedule only if it has one', () => {
    const f = { ...formOf(limits), kind: 'notebook' as const, name: 'N', notebook: '/home/dev/work/notebooks/analysis.ipynb', params: [
      { name: 'desk', kind: 'text' as const, value: '007' }, { name: 'days', kind: 'number' as const, value: '7.5' }, { name: 'full', kind: 'boolean' as const, value: 'true' }, { name: '', kind: 'text' as const, value: '' },
    ] }
    expect(draftOf(f)).toMatchObject({ type: 'notebook', argv: undefined, notebook: '/home/dev/work/notebooks/analysis.ipynb', params: { desk: '007', days: 7.5, full: true }, cron: '' })
    expect(draftOf({ ...f, scheduled: true })).toMatchObject({ type: 'notebook', cron: '0 7 * * 1-5' })
    const back = formOf(limits, { ...job, type: 'notebook', argv: [], notebook: f.notebook, params: { desk: '007', days: 7.5, full: false } })
    expect(back.params).toEqual([{ name: 'desk', kind: 'text', value: '007' }, { name: 'days', kind: 'number', value: '7.5' }, { name: 'full', kind: 'boolean', value: 'false' }])
  })
  it('sends a number that is not one as it was typed, for the server to refuse', () => {
    expect(draftOf({ ...formOf(limits), kind: 'notebook', params: [{ name: 'days', kind: 'number', value: 'seven' }] }).params).toEqual({ days: null })
  })
})

describe('a run in words', () => {
  const run = { id: 'r', job_id: 'j', igloo_id: 'i', status: 'failed', reason: '', trigger: 'schedule', queued_at: '2026-12-22T07:00:00Z', started_at: '2026-12-22T07:00:05Z', ended_at: '2026-12-22T07:03:10Z', exit_code: 2, outputs: [] } as JobRun
  it('gives its duration while it goes and once it ended', () => {
    expect(ranFor(run)).toBe('3 min')
    expect(ranFor({ ...run, ended_at: undefined, status: 'running' }, new Date('2026-12-22T07:00:35Z'))).toBe('30 s')
    expect(ranFor({ ...run, started_at: undefined })).toBe('')
  })
  it('says who or what started it, how long it took and its exit code', () => {
    expect(runWords(run)).toEqual(['By its schedule', 'Took 3 min', 'Exit code 2'])
    expect(runWords({ ...run, trigger: 'manual', status: 'running', ended_at: undefined, exit_code: undefined }, new Date('2026-12-22T07:00:35Z'))).toEqual(['By hand', 'Running for 30 s'])
    expect(runWords({ ...run, status: 'skipped', started_at: undefined, exit_code: undefined, trigger: 'api' })).toEqual(['By a program'])
  })
  it('says how a job last went and when it is next', () => {
    expect(lastText(job)).toBe('Never run')
    expect(lastText({ ...job, last_run: { id: 'r', status: 'failed', reason: '', exit_code: 2, queued_at: run.queued_at } })).toBe('Failed')
    expect(nextText(job)).toBe('')
    expect(nextText({ ...job, next_run_at: '2026-12-23T07:00:00Z' })).toMatch(/Wed.*23 Dec.*07:00|Wed, Dec 23.*7:00/)
  })
})

describe('commandText', () => {
  it('shows the program and its arguments with the spaces in them quoted', () => {
    expect(commandText(job)).toBe('python "risk report.py" --date=today')
    expect(commandText({ ...job, type: 'notebook', argv: [], notebook: '/home/dev/work/notebooks/analysis.ipynb' })).toBe('notebooks/analysis.ipynb')
  })
})

describe('logView', () => {
  const lines = Array.from({ length: 12 }, (_, i) => `line ${i + 1}${i % 2 ? ' WARN' : ''}`)
  it('shows the last lines that match, any case, and counts all of them', () => {
    expect(logView(lines, '', 5)).toEqual({ shown: lines.slice(-5), total: 12, words: 'The last 5 of 12 lines' })
    expect(logView(lines, 'warn', 5)).toMatchObject({ total: 6, words: 'The last 5 of 6 lines that match' })
    expect(logView(lines, 'line 12', 5)).toMatchObject({ shown: ['line 12 WARN'], words: '1 line matches' })
    expect(logView(lines, 'nothing', 5)).toMatchObject({ shown: [], words: 'No line matches' })
    expect(logView(lines, '', 50).words).toBe('12 lines')
  })
})

describe('jobTarget', () => {
  it('opens the job a deep link names, or says why not', () => {
    expect(jobTarget('j', [job], limits)).toBe(job)
    expect(jobTarget('gone', [job], limits)).toBe('This igloo has no such job any more.')
    expect(jobTarget('j', [job], { ...limits, jobs: 'off', why: 'Your policies do not allow jobs.' })).toBe('Your policies do not allow jobs.')
  })
})
