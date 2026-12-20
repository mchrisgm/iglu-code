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
})

// Igloo rows are played back: every person entitled to make igloos in mock mode
// is busy with one in another test, and one running igloo each is the limit.
const running = (id: string, name: string, cpu: number, over: Record<string, unknown> = {}) => ({
  id, name, status: 'running', kind: 'lxc', owner: 'Maya Moore', ownerId: '6a1f0c52-0000-4000-8000-000000000001', groups: [], template: 'base', version: '2026.12.1',
  node: 'pve-mock', ip: '10.77.0.12', uptime: 5400, idle: 120, cpu, memory: 1.5 * 2 ** 30, memoryMax: 4 * 2 ** 30, netIn: 42_000, netOut: 8_100, disk: 0.31,
  quarantined: false, legalHold: false, ...over,
})

const rates = { id: '9b0e7a10-0000-4000-8000-000000000001', name: 'Rates' }
const quants = { id: '9b0e7a10-0000-4000-8000-000000000002', name: 'Quants' }

const playBack = async (page: Page) => {
  await page.routeWebSocket('**/api/admin/live', (ws) => ws.close())
  await page.route(/\/api\/admin\/live\/stream/, (route) => route.fulfill({ status: 503, body: '' }))
  await page.route('**/api/admin/live/snapshot', async (route) => {
    const real = await (await route.fetch()).json()
    real.igloos = [
      running('3e0c1a52-0000-4000-8000-000000000001', 'pricing-model', 0.92, { groups: [rates, quants] }),
      running('3e0c1a52-0000-4000-8000-000000000002', 'churn-notebook', 0.18, { owner: 'Sam Singh', ownerId: '6a1f0c52-0000-4000-8000-000000000002', idle: 3 * 3600, groups: [quants] }),
      running('3e0c1a52-0000-4000-8000-000000000003', 'old-report', 0, { status: 'saved', cpu: null, memory: null, netIn: null, netOut: null, disk: null, uptime: 0, legalHold: true }),
    ]
    real.history = Object.fromEntries(real.igloos.map((ig: { id: string; cpu: number | null }) => [ig.id, { cpu: Array.from({ length: 60 }, (_, i) => Math.abs(Math.sin(i / 6)) * (ig.cpu ?? 0)), memory: Array(60).fill(2 ** 30) }]))
    await route.fulfill({ json: real })
  })
}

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

  await drawer.getByRole('button', { name: 'Close' }).click()
  await expect(drawer).toBeHidden()
})

test('the live console is closed to people without ops.live.view', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Erin Evans') // viewer: admin pages, but not this one
  await page.goto('/admin/live')
  await expect(page.getByRole('heading', { name: 'You don’t have access to the live console' })).toBeVisible()
})
