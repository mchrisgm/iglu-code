import { describe, expect, it } from 'vitest'
import { blocked, breakdown, budgetLine, estimateLine, exportPath, money, monthName, monthsBack, monthSpan, parseMoney, perMonth, quarterSpan, shortMoney, type UsageCost, type UsageRow } from './usageView'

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
    expect(quarterSpan('2026-12')).toEqual({ from: '2026-10-01', to: '2026-12-31' })
    expect(monthName('2026-12')).toBe('December 2026')
  })
  it('have a cost each, and none when nothing ran', () => {
    // Usage from before the first rates has no currency and no price.
    const got = perMonth([row('2026-11', '', 0), row('2026-11', 'GBP', 5), row('2026-12', 'GBP', 7)], ['2026-10', '2026-11', '2026-12'])
    expect(got.map((m) => [m.month, m.currency, m.cost.total])).toEqual([['2026-10', 'GBP', 0], ['2026-11', 'GBP', 5], ['2026-12', 'GBP', 7]])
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
