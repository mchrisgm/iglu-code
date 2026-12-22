import { describe, expect, it } from 'vitest'
import { blocked, breakdown, budgetLine, draftOfRates, drill, estimateLine, exportPath, formOfRates, keptBudget, keptRates, money, monthName, monthsBack, monthSpan, parseMoney, parseThresholds, periods, perMonth, priceText, rateState, rowName, shortMoney, spanOf, spentText, statementPath, usedText, type UsageCost, type UsageRow } from './usageView'

const cost = (over: Partial<UsageCost> = {}): UsageCost => ({ cpu: 0, memory: 0, disk: 0, snapshots: 0, archive: 0, backups: 0, egress: 0, ai: 0, gpu: 0, windows: 0, total: 0, ...over })
const row = (key: string, currency: string, total: number): UsageRow => ({ key, label: '', currency, igloos: 1, used: {} as UsageRow['used'], cost: cost({ total }) })
const budget = { group: { id: 'g', name: 'Quant' }, month_name: 'December', percent: 72, state: 'ok' as const, blocks_starts: false }

describe('money', () => {
  it('is written in the currency of the rates', () => {
    expect(money(12.4, 'GBP')).toBe('£12.40')
    expect(money(1234.5, 'EUR')).toBe('€1,234.50')
    expect(money(0.004, 'GBP')).toBe('£0.00')
    expect(money(3, '')).toBe('No price')
  })
  it('drops the pence above a bar once there are hundreds', () => {
    expect(shortMoney(99.5, 'GBP')).toBe('£99.50')
    expect(shortMoney(1234.5, 'GBP')).toBe('£1,235')
    expect(shortMoney(9999.4, 'GBP')).toBe('£9,999')
    expect(shortMoney(12345, 'GBP')).toMatch(/^£12\.3k$/i) // the case is the browser's
    expect(shortMoney(12345, '')).toBe('No price')
  })
  it('reads a typed amount to the penny', () => {
    expect(parseMoney('1,200.50')).toBe(1200.5)
    expect(parseMoney('')).toBeNull()
    for (const wrong of ['-1', '1.005', 'ten', '1e3', '1000000001']) expect(parseMoney(wrong)).toBeUndefined()
  })
})

describe('the dialog', () => {
  it('says what a month would cost, and that it is an estimate', () => {
    expect(estimateLine({ monthly: 47.04, currency: 'GBP', hours_per_day: 8, days: 21 })).toBe('Estimate: about £47.04 a month, running 8 hours a day for 21 days at today’s rates.')
    expect(estimateLine({ monthly: 5, currency: 'GBP', hours_per_day: 1, days: 1 })).toBe('Estimate: about £5.00 a month, running 1 hour a day for 1 day at today’s rates.')
  })
  it('says how the team’s budget stands', () => {
    expect(budgetLine(budget)).toBe('Your team Quant has used 72% of December’s budget.')
    expect(budgetLine({ ...budget, state: 'used_up', percent: 104 })).toBe('Your team Quant has used 104% of December’s budget.')
    expect(budgetLine({ ...budget, state: 'used_up', percent: 104, blocks_starts: true })).toBe('Your team Quant’s budget for December is used up. Ask your group owner.')
    expect(blocked([budget])).toBe(false)
    expect(blocked([budget, { ...budget, blocks_starts: true }])).toBe(true)
  })
})

describe('months', () => {
  it('count back over a new year, oldest first', () => {
    expect(monthsBack('2027-02', 6)).toEqual(['2026-08', '2026-09', '2026-10', '2026-11', '2026-12', '2027-01', '2027-02'])
    expect(monthSpan('2026-12')).toEqual({ from: '2026-12-01', to: '2026-12-31' })
    expect(monthSpan('2028-02').to).toBe('2028-02-29')
    expect(monthName('2026-12')).toBe('December 2026')
  })
  it('have a cost each, and none when nothing ran', () => {
    // Usage from before the first rates has no currency and no price.
    const got = perMonth([row('2026-11', '', 0), row('2026-11', 'GBP', 5), row('2026-12', 'GBP', 7)], ['2026-10', '2026-11', '2026-12'])
    expect(got.map((m) => [m.month, m.currency, m.cost.total])).toEqual([['2026-10', 'GBP', 0], ['2026-11', 'GBP', 5], ['2026-12', 'GBP', 7]])
  })
  it('have no price when everything in them ran before the first rates', () => {
    const got = perMonth([row('2026-11', '', 0), row('2026-12', 'GBP', 7)], ['2026-11', '2026-12'])
    expect(got.map((m) => m.currency)).toEqual(['', 'GBP'])
  })
})

it('breaks a cost down, the dearest first and nothing that cost nothing', () => {
  expect(breakdown(cost({ cpu: 2, disk: 3, gpu: 0, total: 5 }))).toEqual([
    { key: 'disk', label: 'Disk', amount: 3 },
    { key: 'cpu', label: 'Cores', amount: 2 },
  ])
})

it('exports what the report shows', () => {
  expect(exportPath({ scope: 'all', from: '2026-12-01', to: '2026-12-31', cost_centre: 'CC 1', user: '' }, 'hour')).toBe('/api/usage/export?scope=all&from=2026-12-01&to=2026-12-31&cost_centre=CC+1&detail=hour')
})

describe('the finance report', () => {
  it('covers a month, or some months up to this one', () => {
    expect(spanOf('2026-11', '2026-12')).toEqual({ from: '2026-11-01', to: '2026-11-30' })
    expect(spanOf('last-3', '2026-12')).toEqual({ from: '2026-10-01', to: '2026-12-31' })
    expect(spanOf('nonsense', '2026-12')).toEqual({ from: '2026-12-01', to: '2026-12-31' })
    expect(periods('2026-12').slice(0, 2)).toEqual([
      { value: '2026-12', label: 'December 2026, so far' },
      { value: '2026-11', label: 'November 2026' },
    ])
  })
  it('goes down from a row to what it adds up', () => {
    const at = new URLSearchParams('period=last-6&by=cost_centre')
    expect(drill(at, 'cost_centre', 'CC-1')).toBe('period=last-6&by=group&cost_centre=CC-1')
    expect(drill(new URLSearchParams('by=igloo&user=u1'), 'igloo', 'i1')).toBe('by=day&user=u1&igloo=i1')
    // A month narrows the period instead, and starts again from the top.
    expect(drill(new URLSearchParams('by=month&period=last-6'), 'month', '2026-11')).toBe('by=cost_centre&period=2026-11')
    expect(drill(at, 'day', '2026-12-03')).toBeUndefined()
    expect(drill(at, 'group', '')).toBeUndefined() // billed to no group: nothing to filter by
  })
  it('names a row, whatever has gone since', () => {
    const named = (by: string, key: string, label = '') => rowName(by, { ...row(key, 'GBP', 1), label })
    expect(named('cost_centre', 'CC-1')).toBe('CC-1')
    expect(named('cost_centre', '')).toBe('No cost centre')
    expect(named('group', 'g1', 'Quant')).toBe('Quant')
    expect(named('group', 'g1')).toBe('Deleted group')
    expect(named('group', '')).toBe('Billed to no team')
    expect(named('user', 'u1')).toBe('Deleted account')
    expect(named('month', '2026-12')).toBe('December 2026')
  })
  it('says what was used, leaving out what was not', () => {
    const used = Object.fromEntries(['core_hours', 'core_hours_used', 'memory_gb_hours', 'memory_gb_hours_used', 'disk_gb_hours', 'egress_gb', 'ai_requests', 'gpu_hours', 'windows_vm_hours', 'job_hours'].map((k) => [k, 0])) as UsageRow['used']
    expect(usedText({ ...used, core_hours: 312.4, memory_gb_hours: 1248, egress_gb: 0.26 })).toEqual(['312.4 core hours', '1,248 GB hours of memory', '0.3 GB of traffic'])
    // Rates charge for what was given or what was in use, so both are there to check a cost against.
    expect(usedText({ ...used, core_hours: 8, core_hours_used: 2.14 })).toEqual(['8 core hours (2.1 in use)'])
    expect(usedText(used)).toEqual([])
    expect(usedText({ ...used, ai_requests: 1, gpu_hours: 0.01 })).toEqual(['1 AI request'])
  })
})

describe('budgets', () => {
  it('say what is spent of what, with the top-ups', () => {
    const b = { amount: 800, topped_up: 0, spent: 560, currency: 'GBP', percent: 70 }
    expect(spentText(b)).toBe('£560.00 of £800.00, 70%')
    expect(spentText({ ...b, topped_up: 100, percent: 62 })).toBe('£560.00 of £900.00, 62%')
    expect(spentText({ ...b, amount: undefined, percent: 0 })).toBe('£560.00, no budget')
  })
  it('read the alert levels typed', () => {
    expect(parseThresholds('50, 80,100')).toEqual([50, 80, 100])
    expect(parseThresholds('80 50 50')).toEqual([50, 80])
    expect(parseThresholds('')).toEqual([])
    for (const wrong of ['0', '201', 'half', '50.5']) expect(parseThresholds(wrong)).toBeUndefined()
  })
})

describe('work kept over a sign-in', () => {
  it('comes back only as what was put away', () => {
    expect(keptRates(JSON.parse(JSON.stringify(formOfRates())))).toEqual(formOfRates())
    expect(keptBudget({ doing: 'set', first: '800', second: '50, 80' })).toEqual({ doing: 'set', first: '800', second: '50, 80' })
    for (const other of [undefined, null, 'x', {}, { doing: 'delete', first: '', second: '' }, { doing: 'ask', first: 3, second: '' }, { from: '', currency: 'GBP', basis: 'allocated', prices: {}, ai: [{ name: 1 }], gpu: [] }]) {
      expect(keptRates(other)).toBeUndefined()
      expect(keptBudget(other)).toBeUndefined()
    }
  })
})

describe('rates', () => {
  const rates = { id: 'r', effective_from: '2026-12-01T00:00:00Z', in_force: true, created_at: '', currency: 'GBP', basis: 'allocated' as const, per_vcpu_hour_running: 0.05, per_gb_day_disk: 0.0033, per_gb_egress: 0, per_ai_request: { claude: 0.002 }, per_gpu_hour: {} }
  const wall = (typed: string) => (Number.isNaN(Date.parse(`${typed}Z`)) ? undefined : new Date(`${typed}Z`).toISOString())
  it('list their prices, and say when nothing is charged for', () => {
    expect(priceText(rates)).toEqual([
      { label: 'Core, per hour running', price: '£0.05' },
      { label: 'GB of disk, per day', price: '£0.0033' },
      { label: 'AI request, claude', price: '£0.002' },
    ])
    expect(priceText({ ...rates, per_vcpu_hour_running: 0, per_gb_day_disk: 0, per_ai_request: {} })).toEqual([{ label: 'Everything', price: 'Free' }])
  })
  it('stand before, in or after their time', () => {
    expect(rateState(rates, new Date('2026-12-22'))).toBe('In force')
    expect(rateState({ ...rates, in_force: false, effective_from: '2027-01-01T00:00:00Z' }, new Date('2026-12-22'))).toBe('To come')
    expect(rateState({ ...rates, in_force: false }, new Date('2026-12-22'))).toBe('Over')
  })
  it('are drafted from those in force', () => {
    const form = formOfRates(rates)
    expect(form).toMatchObject({ from: '', currency: 'GBP', basis: 'allocated', ai: [{ name: 'claude', price: '0.002' }], gpu: [] })
    expect(draftOfRates(form, wall).draft).toEqual({ currency: 'GBP', basis: 'allocated', per_vcpu_hour_running: 0.05, per_gb_day_disk: 0.0033, per_ai_request: { claude: 0.002 }, per_gpu_hour: {} })
    expect(formOfRates()).toMatchObject({ currency: 'GBP', ai: [], gpu: [] })
  })
  it('say which field is wrong', () => {
    const form = { ...formOfRates(rates), from: '2027-01-01T00:00', currency: 'gb', gpu: [{ name: '', price: '2' }], ai: [{ name: 'a', price: '1' }, { name: 'a', price: '2' }] }
    form.prices.per_gb_egress = '-1'
    const { draft, wrong } = draftOfRates(form, wall)
    expect(draft).toBeUndefined()
    expect(Object.keys(wrong).sort()).toEqual(['currency', 'per_ai_request', 'per_gb_egress', 'per_gpu_hour'])
    expect(draftOfRates({ ...formOfRates(rates), from: '2027-01-01T00:00' }, wall).draft?.effective_from).toBe('2027-01-01T00:00:00.000Z')
    expect(draftOfRates({ ...formOfRates(rates), from: '2027-01-01T00:30' }, wall).wrong).toHaveProperty('effective_from')
  })
})

it('opens a month’s statement, for one cost centre or all', () => {
  expect(statementPath('2026-12')).toBe('/api/admin/chargeback?month=2026-12&format=html')
  expect(statementPath('2026-12', 'R&D')).toBe('/api/admin/chargeback?month=2026-12&cost_centre=R%26D&format=html')
})
