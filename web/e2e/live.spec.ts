import type { Page } from '@playwright/test'
import { expect, overflow, scan, settled, signInAs, test } from './helpers'

const openLive = async (page: Page) => {
  // Jane is helpdesk: ops.live.view everywhere.
  await signInAs(page, 'Microsoft', 'Jane Jones')
  await page.goto('/admin/users')
  await page.getByRole('navigation', { name: 'Admin' }).getByRole('link', { name: 'Live' }).click()
  await expect(page.getByRole('heading', { name: 'Live', level: 1 })).toBeVisible()
}

test('the live console connects and shows the hosts and the platform', async ({ page }) => {
  await openLive(page)
  await expect(page.locator('[data-tour="live-connection"]')).toHaveText(/^Live · sampled/)
  await expect(page.getByRole('region', { name: 'Platform' })).toContainText('pve-mock')
  await expect(page.getByRole('list', { name: 'Background workers' })).toContainText('provisioner')
  // Alerts need alerts.read, which helpdesk does not have.
  await expect(page.getByText('Unresolved alerts')).toHaveCount(0)
})

// Igloo rows are played back: every person entitled to make igloos in mock mode
// is busy with one in another test, and one running igloo each is the limit.
const running = (id: string, name: string, cpu: number, over: Record<string, unknown> = {}) => ({
  id, name, status: 'running', kind: 'lxc', owner: 'Maya Moore', ownerId: '6a1f0c52-0000-4000-8000-000000000001', groups: [], template: 'base', version: '2026.12.1',
  node: 'pve-mock', ip: '10.77.0.12', uptime: 5400, idle: 120, cpu, memory: 1.5 * 2 ** 30, memoryMax: 4 * 2 ** 30, netIn: 42_000, netOut: 8_100, disk: 0.31,
  apps: ['vscode'], gpus: 0, dataSources: [], sites: [], jobs: [], sessions: [], updateAvailable: false, templateBlocked: false, setupFailed: false, practice: false,
  quarantined: false, legalHold: false, alerts: 0, alertSeverity: '', ...over,
})

const rates = { id: '9b0e7a10-0000-4000-8000-000000000001', name: 'Rates' }
const quants = { id: '9b0e7a10-0000-4000-8000-000000000002', name: 'Quants' }

const playBack = async (page: Page) => {
  await page.routeWebSocket('**/api/admin/live', (ws) => ws.close())
  await page.route(/\/api\/admin\/live\/stream/, (route) => route.fulfill({ status: 503, body: '' }))
  await page.route('**/api/admin/live/snapshot', async (route) => {
    const real = await (await route.fetch()).json()
    real.header.alerts = { critical: 0, high: 2, medium: 0, low: 0 }
    real.igloos = [
      running('3e0c1a52-0000-4000-8000-000000000001', 'pricing-model', 0.92, {
        groups: [rates, quants],
        apps: ['vscode', 'jupyter'],
        gpus: 1,
        gpu: 0.65,
        gpuMemory: 0.4,
        alerts: 2,
        alertSeverity: 'high',
        updateAvailable: true,
        dataSources: [{ slug: 'trades', name: 'Trades', prod: true }],
        sites: [{ id: '5c1d0e20-0000-4000-8000-000000000001', name: 'riskapp', exposure: 'firm', state: 'live', address: 'https://riskapp.apps.firm.internal/' }],
        jobs: [{ run: '7d2e1f30-0000-4000-8000-000000000001', name: 'Nightly VaR', since: '2026-12-20T09:30:00Z' }],
        sessions: [{ kind: 'browser', userId: '6a1f0c52-0000-4000-8000-000000000001', user: 'Maya Moore', app: 'jupyter', since: '2026-12-20T09:12:00Z' },
          { id: '7b1d0e20-0000-4000-8000-000000000001', kind: 'tunnel', userId: '6a1f0c52-0000-4000-8000-000000000001', user: 'Maya Moore', app: 'port 8501', since: '2026-12-20T09:40:00Z' }],
      }),
      running('3e0c1a52-0000-4000-8000-000000000002', 'churn-notebook', 0.18, { owner: 'Sam Singh', ownerId: '6a1f0c52-0000-4000-8000-000000000002', idle: 3 * 3600, groups: [quants], setupFailed: true }),
      running('3e0c1a52-0000-4000-8000-000000000003', 'old-report', 0, { status: 'saved', cpu: null, memory: null, netIn: null, netOut: null, disk: null, uptime: 0, legalHold: true }),
    ]
    real.history = Object.fromEntries(real.igloos.map((ig: { id: string; cpu: number | null }) => [ig.id, { cpu: Array.from({ length: 60 }, (_, i) => Math.abs(Math.sin(i / 6)) * (ig.cpu ?? 0)), memory: Array(60).fill(2 ** 30) }]))
    await route.fulfill({ json: real })
  })
  await page.route(/\/api\/admin\/igloos\/[^/]+\/live$/, (route) => route.fulfill({ json: { data: [], sites: [] } }))
  await page.route(/\/api\/admin\/igloos\/[^/]+\/ports$/, (route) => route.fulfill({ json: { ports: [{ port: 8080, address: '127.0.0.1', process: 'node' }] } }))
}

test('the header strip says what is halted and draining, and the feed links each event to its object', async ({ page }, testInfo) => {
  const node = { status: 'online', cpu: 0.4, cores: 32, memory: 2 ** 36, memoryMax: 2 ** 37, disk: 2 ** 40, diskMax: 2 ** 42 }
  await page.routeWebSocket('**/api/admin/live', (ws) => {
    const send = (type: string, data: unknown) => ws.send(JSON.stringify({ type, data }))
    send('snapshot', {
      sampledAt: '2026-12-20T10:00:00Z',
      history: {},
      igloos: [],
      header: {
        nodes: [{ ...node, name: 'pve1', running: 9, state: 'draining', toMove: 3 }, { ...node, name: 'pve2', running: 12, state: 'active', toMove: 0 }],
        queue: 1, workers: [{ name: 'provisioner', state: 'ok' }], egressDeniesPerMinute: 2, loginsLastHour: 7,
        running: 21, runningCap: 40, browserSessions: 14, tunnels: 3, sshSessions: 2, sitesUp: 5, sitesDown: 1,
        halts: [
          { kind: 'emergency_stop', scope: 'groups', targets: 1, message: '', finished: 4, total: 11 },
          { kind: 'freeze', scope: 'all', targets: 0, message: 'Upgrading Proxmox tonight.', finished: 0, total: 0 },
        ],
        alerts: { critical: 1, high: 0, medium: 3, low: 0 },
      },
    })
    const at = (s: number) => `2026-12-20T10:00:0${s}Z`
    send('event', { at: at(1), kind: 'site', igloo: 'i1', name: 'riskapp', from: 'live', to: 'down' })
    send('event', { at: at(2), kind: 'action', action: 'change_request.propose', detail: 'changePolicy', target: 'change_request', id: 'c1', name: '' })
    send('event', { at: at(3), kind: 'action', action: 'igloo.quarantine', target: 'igloo', id: 'i2', name: 'pricing-model' })
    send('event', { at: at(4), kind: 'action', action: 'alert.raise', detail: 'critical', target: 'alert', id: 'a1', name: 'Mining pool access' })
  })
  await openLive(page)
  const strip = page.getByRole('region', { name: 'Platform' })
  const halts = strip.getByRole('list', { name: 'Freezes and emergency stops' }).getByRole('listitem')
  await expect(halts.first()).toContainText('Emergency stop of the igloos of 1 group: 4 of 11 igloos done.')
  await expect(halts.last()).toContainText('“Upgrading Proxmox tonight.”')
  await expect(strip).toContainText('Draining, 3 to move')
  await expect(strip).toContainText('21 of at most 40 igloos')
  await expect(strip).toContainText('5 up, 1 down')
  await expect(strip).toContainText('3 open')
  await expect(strip.getByRole('link', { name: '1 critical, 3 medium' })).toHaveAttribute('href', '/admin/alerts')

  const feed = page.getByRole('list', { name: 'Events', exact: true })
  await expect(feed.getByRole('link', { name: 'The site riskapp went from Live to Down' })).toHaveAttribute('href', '/admin/hosting')
  await expect(feed.getByRole('link', { name: 'Change proposed: change a policy' })).toHaveAttribute('href', '/admin/changes/c1')
  await expect(feed.getByRole('link', { name: 'pricing-model was quarantined' })).toHaveAttribute('href', '/igloos/i2')
  await expect(feed.getByRole('link', { name: 'Critical alert: Mining pool access' })).toHaveAttribute('href', '/admin/alerts/a1')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/live-header-${testInfo.project.name}.png` })
})

test('without WebSocket or event stream the console polls, and its table sorts and filters', async ({ page }, testInfo) => {
  await playBack(page)
  await openLive(page)
  await expect(page.locator('[data-tour="live-connection"]')).toContainText('Refreshing every 5 seconds')

  const rows = page.getByRole('table', { name: 'Igloos' }).getByRole('row')
  await expect(rows).toHaveCount(4) // the header and three igloos
  const hot = rows.filter({ has: page.getByRole('link', { name: 'pricing-model' }) })
  await expect(hot).toContainText('Running')
  await expect(hot).toContainText('92%')
  await expect(hot).toContainText('1.5 GB of 4 GB')
  await expect(hot.getByRole('img', { name: 'CPU over the last ten minutes' })).toBeVisible()
  await expect(rows.filter({ hasText: 'old-report' })).toContainText('Legal hold')
  // Apps, GPUs, sessions, data (PROD marked in words too), site chips and flags (spec §19.5).
  await expect(hot).toContainText('vscode, jupyter')
  await expect(hot).toContainText('1 · 65%')
  await expect(hot).toContainText('Update available')
  await expect(hot).toContainText('Maya Moore in jupyter')
  await expect(hot).toContainText('Trades PROD')
  await expect(hot.getByRole('link', { name: 'Open riskapp: Live, Everyone at the firm in a new tab' })).toHaveAttribute('href', 'https://riskapp.apps.firm.internal/')
  await expect(rows.filter({ hasText: 'churn-notebook' })).toContainText('Setup failed')
  await page.getByRole('checkbox', { name: 'Has a firm-wide site' }).check()
  await expect(rows).toHaveCount(2)
  await page.getByRole('checkbox', { name: 'Has a firm-wide site' }).uncheck()
  await expect(hot.getByRole('link', { name: 'pricing-model: 2 unresolved alerts, the worst high' })).toBeVisible()
  await page.getByRole('checkbox', { name: 'Has alerts' }).check()
  await expect(rows).toHaveCount(2)
  await page.getByRole('checkbox', { name: 'Has alerts' }).uncheck()

  // Sorting is announced on the column header; missing values go last.
  const cpu = page.getByRole('columnheader', { name: /CPU/ })
  await cpu.getByRole('button').click()
  await expect(cpu).toHaveAttribute('aria-sort', 'descending')
  await expect(rows.nth(1)).toContainText('pricing-model')
  await expect(rows.nth(3)).toContainText('old-report')

  await page.getByRole('checkbox', { name: 'Idle over 2 hours' }).check()
  await expect(rows).toHaveCount(2)
  await expect(rows.nth(1)).toContainText('churn-notebook')
  await page.getByRole('checkbox', { name: 'Idle over 2 hours' }).uncheck()
  await page.getByRole('searchbox', { name: 'Search' }).fill('nothing-like-this')
  await expect(page.getByRole('heading', { name: 'No igloos match' })).toBeVisible()
  await page.getByRole('button', { name: 'Clear filters' }).click()
  await expect(rows).toHaveCount(4)

  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/live-${testInfo.project.name}.png`, fullPage: true })
})

test('views keep filters, sort and columns, and the current view exports as CSV', async ({ page }) => {
  await playBack(page)
  await openLive(page)
  const table = page.getByRole('table', { name: 'Igloos' })
  const rows = table.getByRole('row')
  await expect(rows).toHaveCount(4)

  // The owner's primary group is under their name; the filter matches any of their groups.
  await expect(rows.filter({ hasText: 'pricing-model' })).toContainText('Maya MooreRates')
  await page.getByRole('combobox', { name: 'Group' }).selectOption({ label: 'Quants' })
  await expect(rows).toHaveCount(3)
  await page.getByRole('combobox', { name: 'Group' }).selectOption({ label: 'Rates' })
  await expect(rows).toHaveCount(2)

  await page.getByRole('button', { name: 'Columns' }).click()
  const chooser = page.getByRole('dialog', { name: 'Columns' })
  await expect(chooser.getByRole('checkbox', { name: 'Name' })).toBeDisabled()
  await chooser.getByRole('checkbox', { name: 'Kind' }).uncheck()
  await chooser.getByRole('checkbox', { name: 'Net in' }).uncheck()
  await chooser.getByRole('button', { name: 'Done' }).click()
  await expect(table.getByRole('columnheader', { name: 'Kind' })).toHaveCount(0)
  await expect(table.getByRole('columnheader', { name: 'Net out' })).toHaveCount(1)

  const download = page.waitForEvent('download')
  await page.getByRole('button', { name: 'Export CSV' }).click()
  const file = await (await download).path()
  const { readFile } = await import('node:fs/promises')
  const lines = (await readFile(file, 'utf8')).trim().split('\r\n')
  expect(lines).toHaveLength(2) // the header and the one igloo shown
  expect(lines[0]).not.toContain('Kind')
  expect(lines[0]).toContain('Primary group')
  expect(lines[1]).toContain('pricing-model')
  expect(lines[1]).toContain('Rates; Quants')

  await page.getByRole('button', { name: 'Save view' }).click()
  const save = page.getByRole('dialog', { name: 'Save view' })
  await save.getByRole('textbox', { name: 'Name' }).fill('Rates desk')
  await save.getByRole('button', { name: 'Save' }).click()
  await expect(page.getByRole('combobox', { name: 'View' })).toHaveValue('Rates desk')

  await page.reload()
  await expect(rows).toHaveCount(4) // a reload starts from all igloos
  await page.getByRole('combobox', { name: 'View' }).selectOption('Rates desk')
  await expect(rows).toHaveCount(2)
  await expect(table.getByRole('columnheader', { name: 'Kind' })).toHaveCount(0)
  await settled(page)
  expect((await scan(page)).violations).toEqual([])

  await page.getByRole('button', { name: 'Delete view' }).click()
  await expect(page.getByRole('combobox', { name: 'View' })).toHaveValue('')
  await expect(page.getByRole('combobox', { name: 'View' }).getByRole('option')).toHaveCount(1)
  await expect(table.getByRole('columnheader', { name: 'Kind' })).toHaveCount(1)
})

test('the detail drawer shows an igloo and acts on it', async ({ page }, testInfo) => {
  // Played back like the table: the actions' own endpoints are covered by the server's tests.
  await playBack(page)
  const id = '3e0c1a52-0000-4000-8000-000000000001'
  const sent: string[] = []
  const minutes = Array.from({ length: 30 }, (_, i) => new Date(Date.parse('2026-12-20T10:00:00Z') + i * 60_000).toISOString())
  await page.route(`**/api/igloos/${id}/graphs*`, (route) =>
    route.fulfill({
      json: {
        timeframe: 'hour',
        storageOnly: false,
        points: minutes.map((time, i) => ({ time, cpu: 0.4 + 0.3 * Math.sin(i / 4), cores: 2, memory: 1.5 * 2 ** 30, memoryMax: 4 * 2 ** 30, disk: 6e9, diskMax: 2e10, netIn: 4e4, netOut: 8e3, diskRead: 1e5, diskWrite: 2e5 })),
      },
    }),
  )
  await page.route(`**/api/igloos/${id}/timeline*`, (route) => route.fulfill({ json: { events: [{ id: 2, at: minutes[20], kind: 'started' }, { at: minutes[0], kind: 'created' }] } }))
  await page.route(`**/api/igloos/${id}/disk-usage`, (route) =>
    route.fulfill({ json: { checked: true, path: '/home/dev/work', folders: [{ name: 'data', bytes: 3e9 }, { name: 'notebooks', bytes: 4e8 }], restBytes: 1e8, complete: true, measuredAt: minutes[29] } }),
  )
  await page.route(`**/api/admin/igloos/${id}/live`, (route) =>
    route.fulfill({
      json: {
        data: [{ slug: 'trades', name: 'Trades', prod: true, mode: 'read', connections: 14 }],
        sites: [{ id: '5c1d0e20-0000-4000-8000-000000000001', name: 'riskapp', exposure: 'firm', state: 'live', address: 'https://riskapp.apps.firm.internal/', requests: 230, errors: 3 }],
      },
    }),
  )
  await page.route(`**/api/admin/igloos/${id}/message`, (route) => {
    sent.push(route.request().postData() ?? '')
    return route.fulfill({ json: { delivered: true } })
  })
  await page.route(`**/api/igloos/${id}/stop`, (route) => {
    sent.push(`stop ${route.request().headers()['idempotency-key'] ? 'keyed' : 'unkeyed'}`)
    return route.fulfill({ status: 202, json: {} })
  })
  await openLive(page)

  const row = page.getByRole('table', { name: 'Igloos' }).getByRole('row').filter({ has: page.getByRole('link', { name: 'pricing-model' }) })
  await row.getByRole('button', { name: 'Details and actions for pricing-model' }).click()
  const drawer = page.getByRole('dialog', { name: 'pricing-model' })
  await expect(drawer).toContainText('Maya Moore (Rates)')
  await expect(drawer.getByRole('heading', { name: 'CPU', exact: true })).toBeVisible()
  await expect(drawer.getByRole('list', { name: 'Largest folders' })).toContainText('data')
  await expect(drawer.getByRole('list', { name: 'Events, newest first' }).getByRole('listitem').last()).toContainText('Created')
  await expect(drawer.getByRole('button', { name: 'Start' })).toHaveCount(0)
  const sessions = drawer.getByRole('list', { name: 'Open sessions' })
  await expect(sessions).toContainText('Maya Moore in jupyter')
  await expect(sessions).toContainText('Maya Moore reaches port 8501')
  const closed = page.waitForRequest((r) => r.method() === 'DELETE' && r.url().endsWith('/tunnels/7b1d0e20-0000-4000-8000-000000000001'))
  await page.route('**/tunnels/7b1d0e20-0000-4000-8000-000000000001', (route) => route.fulfill({ status: 204 }))
  await sessions.getByRole('button', { name: 'Close tunnel to port 8501' }).click()
  await closed
  await expect(drawer.getByRole('list', { name: 'Attached data sources' })).toContainText('Read only · 14 connections this hour')
  await expect(drawer.getByRole('list', { name: 'Hosted sites' })).toContainText('Live · Everyone at the firm · 230 requests, 3 errors this hour')
  // Jane holds none of hosting.inspect, hosting.revoke_any, igloos.legal_hold or ops.logs.read.
  await expect(drawer.getByRole('button', { name: 'Revoke' })).toHaveCount(0)
  await expect(drawer.getByRole('button', { name: 'Legal hold' })).toHaveCount(0)
  await expect(drawer.getByText(/Last requests/)).toHaveCount(0)
  // Jane is helpdesk, without ops.logs.read_workspace.
  await expect(drawer.getByRole('region', { name: 'Logs inside the igloo' })).toHaveCount(0)
  await expect(drawer.getByRole('list', { name: 'Busiest processes over the last second' })).toHaveCount(0)
  await expect(drawer.getByRole('region', { name: 'Logs about the igloo' })).toHaveCount(0)
  // What listens is for everyone who may open the drawer.
  await expect(drawer.getByRole('list', { name: 'Listening ports' })).toContainText('127.0.0.1:8080 node')

  await drawer.getByRole('button', { name: 'Message the owner' }).click()
  await drawer.getByRole('textbox', { name: 'Message' }).fill('This node restarts at 6 pm. Please save your work.')
  await drawer.getByRole('button', { name: 'Send' }).click()
  await expect(drawer.getByRole('status')).toContainText('Maya Moore has your message.')

  await drawer.getByRole('group', { name: 'Actions' }).getByRole('button', { name: 'Stop', exact: true }).click()
  const confirm = drawer.getByRole('region', { name: 'Stop pricing-model?' })
  await expect(confirm).toContainText('Its disk is kept')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/live-drawer-${testInfo.project.name}.png` })
  await confirm.getByRole('button', { name: 'Stop', exact: true }).click()
  await expect(drawer.getByRole('status')).toContainText('Stopping pricing-model')
  expect(sent).toEqual(['{"text":"This node restarts at 6 pm. Please save your work."}', 'stop keyed'])

  await drawer.getByRole('button', { name: 'Close', exact: true }).click()
  await expect(drawer).toBeHidden()
})

test('an admin sees the access log, puts a legal hold on and revokes a site from the drawer', async ({ page }, testInfo) => {
  await playBack(page)
  const id = '3e0c1a52-0000-4000-8000-000000000001'
  const site = '5c1d0e20-0000-4000-8000-000000000001'
  const sent: string[] = []
  await page.route(`**/api/admin/igloos/${id}/live`, (route) =>
    route.fulfill({
      json: {
        data: [],
        sites: [
          {
            id: site, name: 'riskapp', exposure: 'firm', state: 'live', address: 'https://riskapp.apps.firm.internal/', requests: 2, errors: 0,
            recent: [{ at: '2026-12-20T10:01:00Z', method: 'GET', path: '/report', status: 200, ms: 12, viewer: 'Sam Singh' }],
          },
        ],
      },
    }),
  )
  await page.route(`**/api/igloos/${id}/timeline*`, (route) => route.fulfill({ json: { events: [{ at: '2026-12-20T09:00:00Z', kind: 'created' }] } }))
  await page.route(`**/api/igloos/${id}/disk-usage`, (route) =>
    route.fulfill({ json: { checked: true, path: '/home/dev/work', folders: [{ name: 'data', bytes: 3e9 }], restBytes: 1e8, complete: true, measuredAt: '2026-12-20T10:00:00Z' } }),
  )
  const asked: string[] = []
  const line = (seq: number, line: Record<string, unknown>) => ({ seq, ts: `2026-12-20T10:0${seq}:00Z`, level: 'INFO', msg: String(line.msg), line })
  await page.route(/\/api\/admin\/logs\/.*[?&]igloo=/, (route) => {
    const url = new URL(route.request().url())
    const source = url.pathname.split('/').pop()!
    asked.push(`${source} ${url.searchParams.get('igloo')}`)
    const lines: Record<string, unknown[]> = { edge: [line(1, { msg: 'GET /report 200' })], data: [line(2, { msg: 'connection to trades allowed' })] }
    return route.fulfill({ json: { lines: lines[source] ?? [] } })
  })
  await page.route(`**/api/admin/igloos/${id}/processes`, (route) =>
    route.fulfill({ json: { processes: [{ pid: 412, user: 'dev', cpu: 0.62, memory: 9e8, command: 'streamlit run app.py' }], ports: [] } }),
  )
  await page.route(`**/api/admin/igloos/${id}/legal-hold`, (route) => {
    sent.push(`${route.request().method()} ${route.request().postData()}`)
    return route.fulfill({ status: 204 })
  })
  await page.route(`**/api/admin/sites/${site}/revoke`, (route) => {
    sent.push(`revoke ${route.request().postData()}`)
    return route.fulfill({ status: 204 })
  })
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.goto('/admin/live')
  const row = page.getByRole('table', { name: 'Igloos' }).getByRole('row').filter({ has: page.getByRole('link', { name: 'pricing-model' }) })
  await row.getByRole('button', { name: 'Details and actions for pricing-model' }).click()
  const drawer = page.getByRole('dialog', { name: 'pricing-model' })

  await drawer.getByText('Last requests (1)').click()
  await expect(drawer.getByRole('list', { name: 'Last requests to riskapp, newest first' })).toContainText('GET /report 200 · 12 ms · Sam Singh')
  // The igloo's own lines from the platform's logs, asked for this igloo alone.
  const about = drawer.getByRole('region', { name: 'Logs about the igloo' })
  for (const source of ['Data', 'Edge']) await about.getByRole('checkbox', { name: source }).check()
  await expect(about).toContainText('GET /report 200')
  await expect(about).toContainText('connection to trades allowed')
  expect(asked).toEqual(expect.arrayContaining([`edge ${id}`, `data ${id}`]))
  await drawer.getByRole('heading', { name: 'Data sources' }).scrollIntoViewIfNeeded()
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/live-drawer-sites-${testInfo.project.name}.png` })

  await drawer.getByRole('group', { name: 'Actions' }).getByRole('button', { name: 'Legal hold' }).click()
  const hold = drawer.getByRole('form', { name: 'Put pricing-model on legal hold?' })
  await hold.getByRole('textbox', { name: 'Reason' }).fill('Litigation LIT-42')
  await hold.getByRole('button', { name: 'Put on legal hold' }).click()
  await expect(drawer.getByRole('status').first()).toContainText('pricing-model is on legal hold') // the log viewer has one too

  await drawer.getByRole('button', { name: 'Revoke' }).click()
  const revoke = page.getByRole('dialog', { name: 'Revoke riskapp' })
  await revoke.getByRole('textbox', { name: 'Reason' }).fill('Shares client data firm-wide')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  await revoke.getByRole('button', { name: 'Revoke the site' }).click()
  await expect(revoke).toBeHidden()
  expect(sent).toEqual(['PUT {"reason":"Litigation LIT-42"}', 'revoke {"reason":"Shares client data firm-wide"}'])
})

test('logs inside an igloo need a reason, and a security investigation can skip the owner notice', async ({ page }, testInfo) => {
  await playBack(page)
  const id = '3e0c1a52-0000-4000-8000-000000000001'
  const asked: unknown[] = []
  await page.route(`**/api/admin/igloos/${id}/workspace-logs`, (route) => {
    asked.push(route.request().postDataJSON())
    const line = (seq: number, level: string, msg: string) => JSON.stringify({ seq, ts: `2026-12-20T10:0${seq}:00Z`, level, msg, line: { unit: 'code-server', msg } })
    return route.fulfill({
      contentType: 'application/x-ndjson',
      body: [line(1, 'INFO', 'HTTP server listening on 127.0.0.1:8080'), line(2, 'WARN', 'extension host slow to start'), line(3, 'INFO', 'token=[masked] accepted')].join('\n') + '\n',
    })
  })
  const sample = (i: number) =>
    JSON.stringify({ ts: new Date(Date.parse('2026-12-20T10:00:00Z') + i * 5000).toISOString(), cpu: 0.2 + i / 10, cores: 2, memory: 2 ** 30, memory_max: 4 * 2 ** 30, net_in: 4e4, net_out: 8e3, disk_read: 1e5 * i, disk_write: 2e5 })
  await page.route(`**/api/admin/igloos/${id}/stats`, (route) => route.fulfill({ contentType: 'application/x-ndjson', body: [0, 1, 2, 3].map(sample).join('\n') + '\n' }))
  await page.route(`**/api/admin/igloos/${id}/processes`, (route) =>
    route.fulfill({
      json: {
        processes: [
          { pid: 412, user: 'dev', cpu: 0.62, memory: 9e8, command: 'python train.py --token [masked]' },
          { pid: 1, user: 'root', cpu: 0, memory: 1.2e7, command: '/sbin/init' },
        ],
        ports: [],
      },
    }),
  )
  // Harry is security: ops.logs.read_workspace and forensics.export for everyone.
  await signInAs(page, 'Microsoft', 'Harry Hill')
  await page.goto('/admin/live')
  const row = page.getByRole('table', { name: 'Igloos' }).getByRole('row').filter({ has: page.getByRole('link', { name: 'pricing-model' }) })
  await row.getByRole('button', { name: 'Details and actions for pricing-model' }).click()
  const drawer = page.getByRole('dialog', { name: 'pricing-model' })
  // The charts come every 5 seconds from the agent; the processes need ops.logs.read_workspace.
  await expect(drawer.getByRole('heading', { name: 'CPU', exact: true })).toBeVisible()
  await expect(drawer.getByText('The igloo’s agent stopped sending; reopen to try again')).toBeVisible() // the played-back stream ends
  await expect(drawer.getByRole('heading', { name: 'Disk I/O', exact: true })).toBeVisible()
  const procs = drawer.getByRole('list', { name: 'Busiest processes over the last second' })
  await expect(procs.getByRole('listitem').first()).toContainText('python train.py --token [masked]')
  await expect(procs.getByRole('listitem').first()).toContainText('dev · 62% CPU')
  await expect(drawer.getByRole('list', { name: 'Listening ports' })).toContainText('127.0.0.1:8080 node')
  if (process.env.IGLU_SCREENSHOTS === '1') await drawer.locator('[data-tour="live-drawer-processes"]').screenshot({ path: `../docs/screenshots/live-drawer-processes-${testInfo.project.name}.png` })
  const logs = drawer.getByRole('region', { name: 'Logs inside the igloo' })
  await logs.getByRole('combobox', { name: 'Service' }).selectOption('code-server')
  const read = logs.getByRole('button', { name: 'Read logs' })
  await logs.getByRole('textbox', { name: 'Reason' }).fill('short')
  await expect(read).toBeDisabled()
  await logs.getByRole('textbox', { name: 'Reason' }).fill('Ticket 4411: the editor will not load')
  await expect(logs).toContainText('Maya Moore is told who is reading')
  await logs.getByRole('checkbox', { name: 'Security investigation' }).check()
  await expect(logs).not.toContainText('Maya Moore is told who is reading')
  await logs.getByRole('checkbox', { name: 'Security investigation' }).uncheck()
  await logs.getByLabel('Read from').fill('2026-12-20T09:30')
  await read.click()

  const box = logs.getByRole('log', { name: 'Log lines of code-server' })
  await expect(box.getByRole('listitem')).toHaveCount(3)
  await expect(box.getByRole('listitem').nth(1)).toContainText('WARN')
  await expect(logs).toContainText('The session ended.')
  expect(asked).toEqual([{ unit: 'code-server', reason: 'Ticket 4411: the editor will not load', security_investigation: false, since: new Date('2026-12-20T09:30').toISOString() }])
  await logs.getByRole('searchbox', { name: 'Search' }).fill('TOKEN')
  await expect(box.getByRole('listitem')).toHaveCount(1)
  await expect(box.locator('mark')).toHaveText('token')
  await logs.getByRole('searchbox', { name: 'Search' }).fill('')
  await logs.getByRole('combobox', { name: 'Level' }).selectOption('WARN')
  await expect(box.getByRole('listitem')).toHaveCount(1)
  // Harry lacks audit.export.
  await expect(logs.getByRole('button', { name: 'Download' })).toHaveCount(0)
  await logs.getByRole('combobox', { name: 'Level' }).selectOption('DEBUG')
  expect((await scan(page)).violations).toEqual([])
  if (process.env.IGLU_SCREENSHOTS === '1') await logs.screenshot({ path: `../docs/screenshots/live-workspace-logs-${testInfo.project.name}.png` })

  // A running job is in the list; its log has no times to read from.
  await logs.getByRole('combobox', { name: 'Service' }).selectOption({ label: 'Job: Nightly VaR' })
  await expect(logs.getByLabel('Read from')).toHaveCount(0)
  await logs.getByRole('button', { name: 'Read logs' }).click()
  await expect.poll(() => asked.at(-1)).toMatchObject({ unit: 'iglu-job-7d2e1f30-0000-4000-8000-000000000001' })
  expect(asked.at(-1)).not.toHaveProperty('since')
  await expect(logs.getByRole('button', { name: 'Read logs' })).toBeVisible()
  // Any other site or job is named by its unit.
  await logs.getByRole('combobox', { name: 'Service' }).selectOption('other')
  await logs.getByRole('textbox', { name: 'Unit' }).fill('Not A Unit')
  await expect(logs.getByRole('button', { name: 'Read logs' })).toBeDisabled()
  await logs.getByRole('textbox', { name: 'Unit' }).fill('iglu-site-docs')
  await expect(logs.getByRole('button', { name: 'Read logs' })).toBeEnabled()
})

test('the live console is closed to people without ops.live.view', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Erin Evans') // viewer: admin pages, but not this one
  await page.goto('/admin/live')
  await expect(page.getByRole('heading', { name: 'You don’t have access to the live console' })).toBeVisible()
})

// The log viewer's lines are played back so its controls can be checked exactly;
// the next test follows the real platform log.
const logLine = (seq: number, ts: string, level: string, msg: string) => ({ seq, ts, level, msg, line: { ts, level, msg } })

test('the log viewer follows, pauses, filters, searches, jumps and exports', async ({ page, context }, testInfo) => {
  await context.grantPermissions(['clipboard-read', 'clipboard-write'])
  let socket: { send: (m: string) => void } | undefined
  const batch = (topic: string, lines: unknown[]) => socket?.send(JSON.stringify({ type: 'log', data: { topic, lines, skipped: 0 } }))
  await page.routeWebSocket('**/api/admin/live', (ws) => {
    socket = ws
    ws.onMessage((m) => {
      const msg = JSON.parse(String(m)) as { type: string; topics?: string[] }
      if (msg.type === 'subscribe' && msg.topics?.includes('logs:platform')) batch('logs:platform', [logLine(41, '2026-12-20T10:05:00Z', 'WARN', 'Disk nearly full on pve-mock')])
    })
  })
  const asked: string[] = []
  await page.route('**/api/admin/logs/platform?*', (route) => {
    const q = new URL(route.request().url()).searchParams
    asked.push(q.get('until') ?? 'newest')
    return route.fulfill({
      json: q.get('until')
        ? { lines: [logLine(0, '2026-12-19T08:59:58Z', 'INFO', 'nightly reconcile finished')] }
        : { lines: [logLine(40, '2026-12-20T10:04:00Z', 'INFO', 'provisioning step done'), logLine(39, '2026-12-20T10:03:00Z', 'DEBUG', 'sampler tick')], next_until: '2026-12-20T10:03:00Z' },
    })
  })
  await page.route('**/api/admin/logs/egress?*', (route) =>
    route.fulfill({ json: { lines: [logLine(3, '2026-12-20T10:04:40Z', 'WARN', 'deny evil.example:443 (not_allowed)')] } }),
  )
  await page.route('**/api/admin/logs/audit?*', (route) =>
    route.fulfill({ json: { lines: [{ ...logLine(7, '2026-12-20T10:04:30Z', 'INFO', 'Carol Clark: auth.login user (success)'), line: { action: 'auth.login' } }] } }),
  )
  // Carol is an admin, with ops.logs.read. No mock person also holds audit.read and
  // audit.export, so the page is told she does; the server's tests check the real rule.
  await page.route('**/api/me', async (route) => {
    const me = await (await route.fetch()).json()
    me.permissions = [...me.permissions, 'audit.read', 'audit.export']
    await route.fulfill({ json: me })
  })
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.goto('/admin/live')
  const logs = page.getByRole('region', { name: 'Logs' })
  const box = logs.getByRole('log', { name: 'Log lines' })
  await expect(box.getByRole('listitem')).toHaveCount(3)
  await expect(box.getByRole('listitem').last()).toContainText('WARN')
  await expect(logs.getByRole('status')).toHaveText('Following · 3 lines')

  // Paused, new lines wait until following again.
  await logs.getByRole('button', { name: 'Pause' }).click()
  batch('logs:platform', [logLine(42, '2026-12-20T10:06:00Z', 'ERROR', 'Proxmox did not answer')])
  await expect(logs.getByRole('status')).toHaveText('Paused · 1 new line · 3 lines')
  await logs.getByRole('button', { name: 'Follow' }).click()
  await expect(box.getByRole('listitem').last()).toContainText('Proxmox did not answer')

  await logs.getByRole('combobox', { name: 'Level' }).selectOption('WARN')
  await expect(box.getByRole('listitem')).toHaveCount(2)
  await logs.getByRole('searchbox', { name: 'Search' }).fill('disk')
  await expect(box.locator('mark')).toHaveText(['Disk'])
  await logs.getByRole('searchbox', { name: 'Search' }).fill('')
  await logs.getByRole('combobox', { name: 'Level' }).selectOption('DEBUG')

  // Sources combine, each line naming its own.
  await logs.getByRole('checkbox', { name: 'Audit' }).check()
  await expect(box.getByRole('listitem').filter({ hasText: 'auth.login' })).toContainText('Audit')
  await logs.getByRole('checkbox', { name: 'Egress' }).check()
  await expect(box.getByRole('listitem').filter({ hasText: 'evil.example' })).toContainText('Egress')
  await logs.getByRole('button', { name: 'Wrap lines' }).click()
  await expect(logs.getByRole('button', { name: 'Wrap lines' })).toHaveAttribute('aria-pressed', 'true')

  await logs.getByRole('button', { name: 'Copy' }).click()
  await expect(logs.getByRole('button', { name: 'Copied' })).toBeVisible()
  const [file] = await Promise.all([page.waitForEvent('download'), logs.getByRole('button', { name: 'Download' }).click()])
  expect(file.suggestedFilename()).toMatch(/^iglu-logs-.+\.jsonl$/)

  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  if (process.env.IGLU_SCREENSHOTS === '1') await logs.screenshot({ path: `../docs/screenshots/live-logs-${testInfo.project.name}.png` })

  // Jumping to a time reads the table, paused; following again returns to now.
  await logs.getByLabel('Jump to').fill('2026-12-19T09:00')
  await logs.getByRole('button', { name: 'Go' }).click()
  await expect(logs.getByRole('status')).toContainText('Showing lines before')
  await expect(box.getByRole('listitem').filter({ hasText: 'nightly reconcile finished' })).toBeVisible()
  await logs.getByRole('button', { name: 'Follow' }).click()
  await expect(box.getByRole('listitem').filter({ hasText: 'provisioning step done' })).toBeVisible()
  expect(asked.filter((a) => a !== 'newest')).toHaveLength(1)
})

test('the platform log follows the real server, without export for those who lack audit.export', async ({ page }) => {
  // Harry is security: ops.logs.read, but neither audit.read nor audit.export.
  await signInAs(page, 'Microsoft', 'Harry Hill')
  await page.goto('/admin/live')
  const logs = page.getByRole('region', { name: 'Logs' })
  await expect(logs.getByRole('checkbox', { name: 'Platform' })).toBeChecked()
  await expect(logs.getByRole('checkbox', { name: 'Provisioning' })).not.toBeChecked()
  await expect(logs.getByRole('checkbox', { name: 'Egress' })).not.toBeChecked()
  await expect(logs.getByRole('checkbox', { name: 'Audit' })).toHaveCount(0)
  // The egress page answers from the real server too, empty or not.
  const answered = page.waitForResponse((r) => r.url().includes('/api/admin/logs/egress') && r.status() === 200)
  await logs.getByRole('checkbox', { name: 'Egress' }).check()
  await answered
  await expect(logs.getByRole('log', { name: 'Log lines' }).getByRole('listitem').first()).toBeVisible()
  await expect(logs.getByRole('button', { name: 'Download' })).toHaveCount(0)
})
