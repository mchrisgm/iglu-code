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
  id, name, status: 'running', kind: 'lxc', owner: 'Maya Moore', ownerId: '6a1f0c52-0000-4000-8000-000000000001', template: 'base', version: '2026.12.1',
  node: 'pve-mock', ip: '10.77.0.12', uptime: 5400, idle: 120, cpu, memory: 1.5 * 2 ** 30, memoryMax: 4 * 2 ** 30, netIn: 42_000, netOut: 8_100, disk: 0.31,
  quarantined: false, legalHold: false, ...over,
})

test('without WebSocket or event stream the console polls, and its table sorts and filters', async ({ page }, testInfo) => {
  await page.routeWebSocket('**/api/admin/live', (ws) => ws.close())
  await page.route(/\/api\/admin\/live\/stream/, (route) => route.fulfill({ status: 503, body: '' }))
  await page.route('**/api/admin/live/snapshot', async (route) => {
    const real = await (await route.fetch()).json()
    real.igloos = [
      running('3e0c1a52-0000-4000-8000-000000000001', 'pricing-model', 0.92),
      running('3e0c1a52-0000-4000-8000-000000000002', 'churn-notebook', 0.18, { owner: 'Sam Singh', ownerId: '6a1f0c52-0000-4000-8000-000000000002', idle: 3 * 3600 }),
      running('3e0c1a52-0000-4000-8000-000000000003', 'old-report', 0, { status: 'saved', cpu: null, memory: null, netIn: null, netOut: null, disk: null, uptime: 0, legalHold: true }),
    ]
    real.history = Object.fromEntries(real.igloos.map((ig: { id: string; cpu: number | null }) => [ig.id, { cpu: Array.from({ length: 60 }, (_, i) => Math.abs(Math.sin(i / 6)) * (ig.cpu ?? 0)), memory: Array(60).fill(2 ** 30) }]))
    await route.fulfill({ json: real })
  })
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

test('the live console is closed to people without ops.live.view', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Erin Evans') // viewer: admin pages, but not this one
  await page.goto('/admin/live')
  await expect(page.getByRole('heading', { name: 'You don’t have access to the live console' })).toBeVisible()
})
