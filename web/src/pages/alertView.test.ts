import { describe, expect, it } from 'vitest'
import {
  actionStatus,
  alertsPath,
  bodyOf,
  chartOf,
  conditionText,
  countsText,
  draftOfRule,
  keptRule,
  limitText,
  minutesText,
  missingNumber,
  outcomeText,
  usualText,
  valueText,
  type AlertDetail,
  type AnomalyRule,
  type AnomalySignal,
} from './alertView'

const cpu: AnomalySignal = { id: 'cpu', label: 'CPU used by an igloo', unit: 'percent', fields: ['no_interactive', 'no_job', 'stop_after_minutes'], actions: ['alert', 'notify_owner', 'stop'], max_window_minutes: 10080 }
const egress: AnomalySignal = { id: 'egress_bytes', label: 'Data', unit: 'gb', fields: ['baseline_factor'], actions: ['alert'], max_window_minutes: 10080 }
const hosts: AnomalySignal = { id: 'egress_host', label: 'Hosts', unit: 'count', fields: ['hosts'], actions: ['alert', 'quarantine'], max_window_minutes: 10080 }
const backup: AnomalySignal = { id: 'backup_gap', label: 'Backup', unit: 'hours', fields: [], actions: ['alert'], max_window_minutes: 0 }
const night: AnomalySignal = { id: 'out_of_hours', label: 'Night', unit: 'count', fields: ['hours'], actions: ['alert'], max_window_minutes: 10080 }

const rule = (over: Partial<AnomalyRule> = {}): AnomalyRule => ({
  id: 'crypto-mining',
  name: 'Possible crypto mining',
  description: '',
  signal: 'cpu',
  condition: { no_interactive: true, no_job: true },
  window_minutes: 30,
  threshold: 90,
  severity: 'high',
  scope_groups: [],
  exempt_groups: [{ id: 'g1', name: 'Quant' }],
  actions: ['alert'],
  cooldown_minutes: 60,
  enabled: true,
  builtin: true,
  version: 3,
  updated_at: '2027-01-01T00:00:00Z',
  ...over,
})

const evidence = (over: Partial<AlertDetail['evidence']>): AlertDetail['evidence'] => ({ signal: 'egress_denied', label: 'x', unit: 'count', value: 3, threshold: 1, window_minutes: 10, step_minutes: 5, series: [], lines: [], ...over })

describe('alert counts', () => {
  it('names each severity there is, worst first', () => {
    expect(countsText({ low: 1, medium: 0, high: 2, critical: 1 })).toBe('1 critical, 2 high, 1 low')
    expect(countsText({ low: 0, medium: 0, high: 0, critical: 0 })).toBe('None')
  })
})

describe('the alerts list', () => {
  const path = (query: string, before?: string) => alertsPath(new URLSearchParams(query), 'me-1', before)
  it('asks for what is not closed yet unless told otherwise', () => {
    expect(path('')).toBe('/api/admin/alerts?status=open&status=acknowledged')
    expect(path('status=resolved')).toBe('/api/admin/alerts?status=resolved')
    expect(path('status=all')).toBe('/api/admin/alerts')
  })
  it('passes the other filters on, and nothing it does not know', () => {
    expect(path('status=all&severity=high&rule=gpu-idle&igloo=i1&user=u1&mine=1&x=y', 'a9')).toBe('/api/admin/alerts?severity=high&rule=gpu-idle&user=u1&igloo=i1&assignee=me-1&before=a9')
  })
  it('falls back to the open ones for a status or severity it does not know', () => {
    expect(path('status=odd&severity=odd')).toBe('/api/admin/alerts?status=open&status=acknowledged')
  })
})

describe('amounts', () => {
  it('says a value in its unit', () => {
    expect(valueText(96.44, 'percent')).toBe('96.4%')
    expect(valueText(12, 'gb')).toBe('12 GB')
    expect(valueText(0.004, 'gb')).toBe('4 MB')
    expect(valueText(1234, 'count')).toBe('1,234')
    expect(valueText(11.5, 'times')).toBe('11.5 times the usual')
    expect(valueText(49, 'hours')).toBe('49 hours')
    expect(valueText(1, 'hours')).toBe('1 hour')
  })
  it('says minutes in the largest unit that fits', () => {
    expect(minutesText(1)).toBe('1 minute')
    expect(minutesText(90)).toBe('90 minutes')
    expect(minutesText(120)).toBe('2 hours')
    expect(minutesText(10080)).toBe('7 days')
  })
  it('says a limit, and over what time where there is one', () => {
    expect(limitText('cpu', 'percent', 90, 30)).toBe('Over 90% for 30 minutes')
    expect(limitText('gpu_idle', 'percent', 5, 60)).toBe('Under 5% for 1 hour')
    expect(limitText('egress_host', 'count', 0, 10)).toBe('Any in 10 minutes')
    expect(limitText('egress_denied', 'count', 50, 10)).toBe('More than 50 in 10 minutes')
    expect(limitText('site_traffic', 'times', 10, 60)).toBe('Over 10 times the usual in 1 hour')
    expect(limitText('backup_gap', 'hours', 48, 0)).toBe('More than 48 hours')
  })
  it('says what is usual over the same time', () => {
    expect(usualText(evidence({ unit: 'gb', baseline: 0.5, window_minutes: 120 }))).toBe('1 GB in 2 hours at a busy time')
    expect(usualText(evidence({ unit: 'times', baseline: 40, window_minutes: 60 }))).toBe('40 requests in 1 hour at a busy time')
    expect(usualText(evidence({}))).toBe('')
  })
})

describe('evidence', () => {
  it('counts nothing in the steps that have no record, over the whole window', () => {
    const chart = chartOf(evidence({ window_minutes: 20, step_minutes: 5, series: [{ at: '2027-01-01T00:10:00Z', value: 4 }, { at: '2027-01-01T00:20:00Z', value: 2 }] }))
    expect(chart.times).toEqual(['2027-01-01T00:05:00.000Z', '2027-01-01T00:10:00.000Z', '2027-01-01T00:15:00.000Z', '2027-01-01T00:20:00.000Z'])
    expect(chart.values).toEqual([0, 4, 0, 2])
  })
  it('leaves a gap where a level was not measured', () => {
    const chart = chartOf(evidence({ unit: 'percent', window_minutes: 3, step_minutes: 1, series: [{ at: '2027-01-01T00:01:00Z', value: 91 }, { at: '2027-01-01T00:03:00Z', value: 95 }] }))
    expect(chart.values).toEqual([91, null, 95])
  })
  it('shows a day for what is counted by the hour', () => {
    expect(chartOf(evidence({ unit: 'gb', window_minutes: 60, step_minutes: 60, series: [{ at: '2027-01-01T10:00:00Z', value: 6 }] })).times).toHaveLength(24)
  })
  it('keeps a series without steps as it is', () => {
    expect(chartOf(evidence({ unit: 'percent', step_minutes: 0, series: [{ at: '2027-01-01T10:00:00Z', value: 92 }] })).values).toEqual([92])
    expect(chartOf(evidence({ series: [] })).times).toEqual([])
  })
  it('says what became of a line', () => {
    const line = { at: '', what: 'pool.example:443', count: 12 }
    expect(outcomeText({ ...line, outcome: 'allowed' })).toBe('12 times, let through')
    expect(outcomeText({ ...line, count: 1, outcome: 'not_allowed' })).toBe('once, not allowed')
    expect(outcomeText({ ...line, outcome: 'mb' })).toBe('12 MB')
    expect(outcomeText({ ...line, outcome: '' })).toBe('12 times')
    expect(outcomeText({ ...line, count: 0, outcome: '' })).toBe('')
  })
  it('says how far an action got', () => {
    const when = () => '14:05'
    expect(actionStatus({ action: 'stop', status: 'waiting', due_at: 'x' }, when)).toBe('Waits until 14:05, and is dropped if the rule stops firing')
    expect(actionStatus({ action: 'stop', status: 'pending' }, when)).toBe('Under way')
    expect(actionStatus({ action: 'quarantine', status: 'done', at: 'x' }, when)).toBe('Done 14:05')
    expect(actionStatus({ action: 'quarantine', status: 'failed', note: 'the igloo is gone' }, when)).toBe('Failed: the igloo is gone')
    expect(actionStatus({ action: 'stop', status: 'cancelled' }, when)).toBe('Dropped')
  })
})

describe('a rule in words', () => {
  it('says its limit and what else it asks', () => {
    expect(conditionText(rule(), cpu)).toBe('Over 90% for 30 minutes, while nobody uses the igloo and no job runs')
    expect(conditionText(rule({ condition: { baseline_factor: 10 }, threshold: 5, window_minutes: 60, signal: 'egress_bytes' }), egress)).toBe('Over 5 GB in 1 hour, or 10 times the usual')
    expect(conditionText(rule({ signal: 'backup_gap', condition: {}, threshold: 48 }), backup)).toBe('More than 48 hours')
    expect(conditionText(rule({ signal: 'out_of_hours', condition: { from_hour: 0, to_hour: 5 }, threshold: 0 }), night)).toBe('Any in 30 minutes, between 00:00 and 05:00')
  })
})

describe('the rule form', () => {
  it('starts from the rule and gives the same rule back', () => {
    const d = draftOfRule(rule(), cpu)
    expect(bodyOf(d, cpu)).toEqual({
      name: 'Possible crypto mining',
      description: '',
      condition: { no_interactive: true, no_job: true },
      window_minutes: 30,
      threshold: 90,
      severity: 'high',
      scope_groups: [],
      exempt_groups: ['g1'],
      actions: ['alert'],
      cooldown_minutes: 60,
      enabled: true,
    })
  })
  it('sends only what the signal takes, so a change of signal leaves nothing behind', () => {
    const d = { ...draftOfRule(rule(), cpu), signal: 'egress_host', hosts: ' .pool.example\nmine.example,x.example ', actions: ['alert', 'notify_owner', 'quarantine'] }
    const body = bodyOf(d, hosts)
    expect(body.condition).toEqual({ hosts: ['.pool.example', 'mine.example', 'x.example'] })
    expect(body.actions).toEqual(['alert', 'quarantine'])
  })
  it('sends the wait before a stop only when the rule stops igloos', () => {
    const d = { ...draftOfRule(rule({ condition: { stop_after_minutes: 120 }, actions: ['alert', 'stop'] }), cpu) }
    expect(bodyOf(d, cpu).condition).toEqual({ stop_after_minutes: 120 })
    expect(bodyOf({ ...d, actions: ['alert'] }, cpu).condition).toEqual({})
  })
  it('keeps a keyword with spaces in one piece', () => {
    const commands: AnomalySignal = { ...hosts, id: 'commands', fields: ['keywords'] }
    const d = { ...draftOfRule(undefined, commands), keywords: 'xmrig\nbase64 -d | sh\n\n' }
    expect(bodyOf(d, commands).condition).toEqual({ keywords: ['xmrig', 'base64 -d | sh'] })
  })
  it('names the number that was left out, of those the signal uses', () => {
    const d = { ...draftOfRule(undefined, night), fromHour: '22', toHour: '6' }
    expect(missingNumber(d, night)).toBeUndefined()
    expect(bodyOf(d, night).condition).toEqual({ from_hour: 22, to_hour: 6 })
    expect(missingNumber({ ...d, threshold: ' ' }, night)).toBe('threshold')
    expect(missingNumber({ ...d, toHour: '' }, night)).toBe('hours')
    expect(missingNumber({ ...d, factor: 'x' }, night)).toBeUndefined()
    expect(missingNumber({ ...d, factor: 'x' }, egress)).toBe('baseline_factor')
  })
  it('restores only a draft that still has its shape', () => {
    const d = draftOfRule(rule(), cpu)
    expect(keptRule(JSON.parse(JSON.stringify(d)))).toEqual(d)
    expect(keptRule({ name: 'x' })).toBeUndefined()
    expect(keptRule(null)).toBeUndefined()
  })
})
