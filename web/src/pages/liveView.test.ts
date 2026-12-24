import { describe, expect, it } from 'vitest'
import { alertBadge, applyDelta, columns, csvField, durationText, eventLink, eventText, filterIgloos, flags, gpuCell, groups, haltText, historyLength, nodeBadge, noFilters, parseViews, sessionText, sortIgloos, sparkline, statusNow, toCSV, windowed, withView, type LiveIgloo, type Snapshot } from './liveView'

const igloo = (over: Partial<LiveIgloo>): LiveIgloo => ({
  id: 'a', name: 'alpha', status: 'running', kind: 'lxc', owner: 'Alice Adams', ownerId: 'u1', groups: [], template: 'python', version: '1',
  node: 'pve1', ip: '10.0.0.2', uptime: 60, idle: 0, cpu: 0.1, memory: 100, memoryMax: 400, netIn: null, netOut: null, disk: 0.2,
  apps: [], gpus: 0, gpu: null, gpuMemory: null, dataSources: [], sites: [], jobs: [], sessions: [], updateAvailable: false, templateBlocked: false, setupFailed: false, practice: false,
  quarantined: false, legalHold: false, alerts: 0, alertSeverity: '', ...over,
})

const snap = (igloos: LiveIgloo[]): Snapshot => ({
  sampledAt: '2026-12-20T10:00:00Z',
  header: { nodes: [], queue: 0, workers: [], egressDeniesPerMinute: 0, loginsLastHour: 0, running: 0, runningCap: 0, browserSessions: 0, tunnels: 0, sshSessions: 0, sitesUp: 0, sitesDown: 0, halts: [], alerts: null },
  igloos,
  history: Object.fromEntries(igloos.map((ig) => [ig.id, { cpu: [0.1], memory: [100] }])),
})

describe('statusNow', () => {
  it('takes whichever is newer, the igloo as loaded or its live figures', () => {
    const loaded = { status: 'running', status_at: '2026-12-20T10:00:02.345678Z' }
    const live = (sampledAt: string, status: string) => ({ igloo: igloo({ status }), sampledAt })
    expect(statusNow(loaded, {})).toBe('running')
    expect(statusNow(loaded, live('2026-12-20T10:00:00.1Z', 'starting'))).toBe('running') // read before it ran
    expect(statusNow(loaded, live('2026-12-20T10:00:05.123456789Z', 'stopping'))).toBe('stopping')
    expect(statusNow(loaded, { sampledAt: '2026-12-20T10:00:05Z' })).toBe('running') // not among the live ones
  })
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

describe('groups', () => {
  const rates = { id: 'g1', name: 'Rates' }
  const quants = { id: 'g2', name: 'Quants' }
  const list = [igloo({ id: 'a', groups: [rates, quants] }), igloo({ id: 'b', name: 'beta', groups: [quants] }), igloo({ id: 'c', name: 'gamma' })]

  it('filters by any of the owner’s groups, not only the primary one', () => {
    expect(filterIgloos(list, { ...noFilters, group: 'g2' }).map((ig) => ig.id)).toEqual(['a', 'b'])
    expect(filterIgloos(list, { ...noFilters, group: 'g1' }).map((ig) => ig.id)).toEqual(['a'])
  })

  it('offers each group once, by name', () => {
    expect(groups(list)).toEqual([quants, rates])
  })
})

describe('CSV', () => {
  it('neutralises formulas and quotes what needs it', () => {
    expect(csvField('=HYPERLINK("x")')).toBe(`"'=HYPERLINK(""x"")"`)
    expect(csvField('-1+2')).toBe("'-1+2")
    expect(csvField('@sum')).toBe("'@sum")
    expect(csvField('a,b')).toBe('"a,b"')
    expect(csvField('plain')).toBe('plain')
    expect(csvField(-3)).toBe('-3')
    expect(csvField(null)).toBe('')
  })

  it('writes the rows shown with the columns shown, numbers in plain units', () => {
    const shown = columns.filter((c) => ['name', 'owner', 'cpu'].includes(c.key))
    const csv = toCSV([igloo({ cpu: 0.256, groups: [{ id: 'g1', name: 'Rates' }, { id: 'g2', name: 'Quants' }] }), igloo({ id: 'b', name: 'beta', status: 'stopped', cpu: null })], shown)
    expect(csv.split('\r\n')).toEqual([
      'Name,Alerts,Quarantined,Legal hold,Update available,Blocked template,Setup failed,Practice,Owner,Primary group,Groups,CPU (%)',
      'alpha,0,no,no,no,no,no,no,Alice Adams,Rates,Rates; Quants,25.6',
      'beta,0,no,no,no,no,no,no,Alice Adams,,,',
      '',
    ])
  })
})

describe('saved views', () => {
  it('drops malformed entries and unknown columns, and keeps the name column', () => {
    const raw = JSON.stringify([
      { name: ' Hot ones ', filters: { hot: true, q: 7 }, sort: { key: 'cpu', descending: true }, hidden: ['kind', 'name', 'bogus'] },
      { name: '' },
      'nonsense',
      { name: 'Bad sort', sort: { key: 'constructor' } },
    ])
    expect(parseViews(raw)).toEqual([
      { name: 'Hot ones', filters: { ...noFilters, hot: true }, sort: { key: 'cpu', descending: true }, hidden: ['kind'] },
      { name: 'Bad sort', filters: noFilters, sort: { key: 'name', descending: false }, hidden: [] },
    ])
    expect(parseViews('{not json')).toEqual([])
    expect(parseViews(null)).toEqual([])
  })

  it('replaces a view of the same name and puts it first', () => {
    const a = { name: 'A', filters: noFilters, sort: { key: 'name' as const, descending: false }, hidden: [] }
    const b = { ...a, name: 'B' }
    expect(withView([a, b], { ...b, hidden: ['kind'] }).map((v) => [v.name, v.hidden])).toEqual([['B', ['kind']], ['A', []]])
  })
})

describe('sessions, sites and flags', () => {
  const site = (exposure: 'private' | 'iglu_users' | 'firm', name = 'app') => ({ id: name, name, exposure, state: 'live', address: '' })
  it('filters to igloos with a firm-wide site and finds sites and apps by search', () => {
    const rows = [igloo({ id: 'a', sites: [site('firm', 'riskapp')], apps: ['vscode'] }), igloo({ id: 'b', name: 'beta', sites: [site('iglu_users')], apps: ['jupyter'] })]
    expect(filterIgloos(rows, { ...noFilters, firm: true }).map((ig) => ig.id)).toEqual(['a'])
    expect(filterIgloos(rows, { ...noFilters, q: 'riskapp' }).map((ig) => ig.id)).toEqual(['a'])
    expect(filterIgloos(rows, { ...noFilters, q: 'jupyter' }).map((ig) => ig.id)).toEqual(['b'])
  })
  it('filters to igloos with alerts, names the worst of them, and keeps the filter in a saved view', () => {
    const rows = [igloo({ id: 'a' }), igloo({ id: 'b', name: 'beta', alerts: 2, alertSeverity: 'high' })]
    expect(filterIgloos(rows, { ...noFilters, alerts: true }).map((ig) => ig.id)).toEqual(['b'])
    expect(alertBadge(rows[0])).toBeUndefined()
    expect(alertBadge(rows[1])).toEqual({ label: '2 alerts', tone: 'danger', title: '2 unresolved alerts, the worst high' })
    expect(alertBadge(igloo({ alerts: 1, alertSeverity: 'low' }))).toEqual({ label: '1 alert', tone: 'neutral', title: '1 unresolved alert, low' })
    expect(parseViews(JSON.stringify([{ name: 'a', filters: { alerts: true } }]))[0].filters.alerts).toBe(true)
  })
  it('says how busy the GPUs of an igloo are, where that is known', () => {
    expect([{}, { gpus: 1 }, { gpus: 2, gpu: 0.654 }].map((o) => gpuCell(igloo(o)))).toEqual(['–', '1', '2 · 65%'])
  })

  it('sorts by how many sessions an igloo has', () => {
    const s = { kind: 'browser' as const, userId: 'u1', user: 'Alice Adams', since: '2026-12-21T10:00:00Z' }
    const rows = [igloo({ id: 'a', sessions: [] }), igloo({ id: 'b', name: 'beta', sessions: [{ ...s, app: 'vscode' }, { ...s, app: 'jupyter' }, { ...s, id: 't1', kind: 'tunnel', app: 'port 8501' }, { ...s, id: 'c1', kind: 'collaboration', user: 'Bob Brown', app: 'pair' }] })]
    expect(sortIgloos(rows, 'sessions', true).map((ig) => ig.id)).toEqual(['b', 'a'])
    expect(sessionText(rows[1])).toBe('Alice Adams in vscode, jupyter, a tunnel to port 8501; Bob Brown in a session as pair')
  })
  it('lists flags worst first and keeps saved views’ firm filter', () => {
    expect(flags(igloo({ updateAvailable: true, quarantined: true, setupFailed: true })).map((f) => f.label)).toEqual(['Quarantined', 'Setup failed', 'Update available'])
    expect(parseViews(JSON.stringify([{ name: 'firm', filters: { firm: true } }]))[0].filters.firm).toBe(true)
  })
})

describe('the header strip', () => {
  it('names what Iglu does with a node that is online', () => {
    expect(nodeBadge({ status: 'online', state: 'active', toMove: 0 })).toEqual({ label: 'Online', tone: 'info' })
    expect(nodeBadge({ status: 'online', state: 'draining', toMove: 3 }).label).toBe('Draining, 3 to move')
    expect(nodeBadge({ status: 'offline', state: 'draining', toMove: 3 })).toEqual({ label: 'offline', tone: 'danger' })
  })
  it('says what is halted, and for whom', () => {
    const halt = { kind: 'freeze', scope: 'all', targets: 0, message: 'Upgrading Proxmox.', finished: 0, total: 0 } as const
    expect(haltText(halt)).toBe('Freeze on every igloo: none can be created, started or resumed. “Upgrading Proxmox.”')
    expect(haltText({ ...halt, scope: 'users', targets: 2, message: '' })).toBe('Freeze on the igloos of 2 people: none can be created, started or resumed.')
    expect(haltText({ ...halt, kind: 'emergency_stop', scope: 'groups', targets: 1, finished: 5, total: 12 })).toBe('Emergency stop of the igloos of 1 group: 5 of 12 igloos done.')
  })
})

describe('the events feed', () => {
  const action = (action: string, target: string, detail?: string) => ({ at: '', name: 'alpha', kind: 'action', action, target, id: '7', detail })
  it('puts each kind of event in words, linked to its object', () => {
    for (const [event, text, link] of [
      [{ at: '', igloo: 'a', name: 'riskapp', kind: 'site', from: 'live', to: 'down' }, 'The site riskapp went from Live to Down', '/admin/hosting'],
      [{ at: '', igloo: 'a', name: 'alpha', kind: 'status', from: 'running', to: 'stopping' }, 'alpha went from Running to Stopping', '/igloos/a'],
      [action('igloo.quarantine', 'igloo'), 'alpha was quarantined', '/igloos/7'],
      [action('igloo.legal_hold', 'igloo', 'false'), 'The legal hold on alpha was lifted', '/igloos/7'],
      [action('download.approve', 'download', 'pending'), 'A download from alpha was approved once, and waits for another approver', '/approvals/downloads/7'],
      [action('duplicate.approve', 'download', 'approved'), 'Duplicating alpha was approved', '/approvals/downloads/7'],
      [action('access_request.decide', 'access_request', 'denied'), 'An access request was refused', '/requests'],
      [action('change_request.propose', 'change_request', 'changePolicy'), 'Change proposed: change a policy', '/admin/changes/7'],
      [action('alert.raise', 'alert', 'high'), 'High alert: alpha', '/admin/alerts/7'],
      [action('ops.freeze', 'freeze', 'groups'), 'A freeze on some groups was set', '/admin/operations'],
    ] as const) {
      expect(eventText(event)).toBe(text)
      expect(eventLink(event)).toBe(link)
    }
  })
})

it('labels a practice igloo', () => {
  expect(flags(igloo({ practice: true })).map((f) => f.label)).toEqual(['Practice'])
})
