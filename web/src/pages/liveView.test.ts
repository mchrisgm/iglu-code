import { describe, expect, it } from 'vitest'
import { applyDelta, durationText, eventText, filterIgloos, historyLength, noFilters, sortIgloos, sparkline, windowed, type LiveIgloo, type Snapshot } from './liveView'

const igloo = (over: Partial<LiveIgloo>): LiveIgloo => ({
  id: 'a', name: 'alpha', status: 'running', kind: 'lxc', owner: 'Alice Adams', ownerId: 'u1', template: 'python', version: '1',
  node: 'pve1', ip: '10.0.0.2', uptime: 60, idle: 0, cpu: 0.1, memory: 100, memoryMax: 400, netIn: null, netOut: null, disk: 0.2,
  quarantined: false, legalHold: false, ...over,
})

const snap = (igloos: LiveIgloo[]): Snapshot => ({
  sampledAt: '2026-12-20T10:00:00Z',
  header: { nodes: [], queue: 0, workers: [], egressDeniesPerMinute: 0, loginsLastHour: 0 },
  igloos,
  history: Object.fromEntries(igloos.map((ig) => [ig.id, { cpu: [0.1], memory: [100] }])),
})

describe('applyDelta', () => {
  it('changes fields, adds, removes and keeps history', () => {
    const s = snap([igloo({}), igloo({ id: 'b', name: 'beta', status: 'stopped', cpu: null, memory: null })])
    const next = applyDelta(s, {
      sampledAt: '2026-12-20T10:00:05Z',
      igloos: { a: { cpu: 0.5 } },
      removed: ['b'],
      added: [igloo({ id: 'c', name: 'gamma' })],
      header: { queue: 2 },
    })
    expect(next.igloos.map((ig) => ig.id)).toEqual(['a', 'c'])
    expect(next.igloos[0].cpu).toBe(0.5)
    expect(next.history.a.cpu).toEqual([0.1, 0.5])
    expect(next.history.c.cpu).toEqual([0.1])
    expect(next.header.queue).toBe(2)
    expect(next.history.b).toBeUndefined()
    expect(s.igloos[0].cpu).toBe(0.1) // the old snapshot is left alone
  })

  it('caps history at ten minutes', () => {
    const s = snap([igloo({})])
    s.history.a.cpu = Array(historyLength).fill(0)
    expect(applyDelta(s, { sampledAt: 'later' }).history.a.cpu).toHaveLength(historyLength)
  })
})

describe('filter and sort', () => {
  const list = [
    igloo({ id: '1', name: 'zeta', cpu: 0.9 }),
    igloo({ id: '2', name: 'alpha', cpu: null, status: 'stopped', owner: 'Bob Brown', ownerId: 'u2', node: 'pve2' }),
    igloo({ id: '3', name: 'mid', cpu: 0.3, idle: 3 * 3600, ip: '10.0.0.9' }),
  ]
  it('filters by search and choices', () => {
    expect(filterIgloos(list, { ...noFilters, q: 'BOB' }).map((ig) => ig.id)).toEqual(['2'])
    expect(filterIgloos(list, { ...noFilters, q: '10.0.0.9' }).map((ig) => ig.id)).toEqual(['3'])
    expect(filterIgloos(list, { ...noFilters, hot: true }).map((ig) => ig.id)).toEqual(['1'])
    expect(filterIgloos(list, { ...noFilters, idle: true }).map((ig) => ig.id)).toEqual(['3'])
    expect(filterIgloos(list, { ...noFilters, node: 'pve2', status: 'stopped' }).map((ig) => ig.id)).toEqual(['2'])
  })
  it('sorts with missing values last either way', () => {
    expect(sortIgloos(list, 'cpu', true).map((ig) => ig.id)).toEqual(['1', '3', '2'])
    expect(sortIgloos(list, 'cpu', false).map((ig) => ig.id)).toEqual(['3', '1', '2'])
    expect(sortIgloos(list, 'name', false).map((ig) => ig.id)).toEqual(['2', '3', '1'])
  })
})

describe('text and geometry', () => {
  it('writes durations by their largest units', () => {
    expect([durationText(5), durationText(600), durationText(3600 + 300), durationText(3 * 86400 + 7200)]).toEqual(['5 s', '10 min', '1 h 5 min', '3 d 2 h'])
  })
  it('names status changes in words', () => {
    expect(eventText({ at: '', igloo: 'a', name: 'alpha', kind: 'status', from: 'running', to: 'stopping' })).toBe('alpha went from Running to Stopping')
  })
  it('draws a sparkline from the right edge', () => {
    expect(sparkline([0], 1, 119, 10)).toBe('')
    expect(sparkline([0, 1], 1, 119, 10)).toBe('118.0,10.0 119.0,0.0')
  })
  it('windows a long list', () => {
    expect(windowed(1000, 0, 360, 36)).toEqual({ first: 0, last: 18 })
    expect(windowed(1000, 3600, 360, 36)).toEqual({ first: 92, last: 118 })
    expect(windowed(5, 0, 360, 36)).toEqual({ first: 0, last: 5 })
  })
})
