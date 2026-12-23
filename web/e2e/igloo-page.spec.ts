import type { Page } from '@playwright/test'
import { expect, overflow, scan, settled, signInAs, test } from './helpers'

const shot = async (page: Page, name: string, project: string) => {
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/${name}-${project}.png`, fullPage: true })
}

// Each screen size uses a person who makes no igloos in any other test: one running igloo each is the limit.
const people = { desktop: ['Microsoft', 'Maya Moore'], 'phone-360': ['GitHub', 'Hugo Hale'] } as const

test('the igloo page shows usage charts, disk usage by folder and events', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  const name = `charts-${project === 'desktop' ? 'desk' : 'phone'}`
  const [provider, person] = people[project as keyof typeof people]
  await signInAs(page, provider, person)
  await expect(page.getByRole('heading', { name: 'Dashboard' })).toBeVisible()

  const made = await page.evaluate(async (name) => {
    const list = async () => ((await (await fetch('/api/igloos')).json()) as { igloos: { id: string; name: string }[] }).igloos
    for (const i of (await list()).filter((i) => i.name === name)) await fetch(`/api/igloos/${i.id}?confirm=${i.name}`, { method: 'DELETE' })
    for (let tries = 0; (await list()).some((i) => i.name === name) && tries < 100; tries++) await new Promise((r) => setTimeout(r, 200))
    const res = await fetch('/api/igloos', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ name, description: 'Usage charts', template_id: 'base', settings: { 'igloos.cores': 2, 'igloos.memory_mb': 4096, 'igloos.disk_gb': 20 } }),
    })
    return `${res.status} ${await res.text()}`
  }, name)
  expect(made).toMatch(/^202/)
  await page.reload()

  const card = page.getByRole('listitem').filter({ has: page.getByRole('heading', { name }) })
  await expect(card).toContainText('Running', { timeout: 20_000 })
  await card.getByRole('link', { name, exact: true }).click()

  await expect(page.getByRole('heading', { name, level: 1 })).toBeVisible()
  // Contractors' commands are recorded, and the page says so (spec §12.13).
  await expect(page.locator('[data-tour="igloo-recorded"]')).toHaveCount(person === 'Hugo Hale' ? 1 : 0)
  // Its settings export as a file that also starts an .iglu.yml (spec §13.4).
  const exported = await page.request.get((await page.getByRole('link', { name: 'Export settings' }).getAttribute('href')) ?? '')
  expect(exported.headers()['content-disposition']).toBe(`attachment; filename=${name}.yaml`)
  expect(await exported.text()).toMatch(/^version: 1\ntemplate: base\n/)
  // Live figures arrive over the owner's own view of their igloos, sampled every
  // 5 seconds, so the first ones may still be from before it ran.
  const now = page.getByRole('region', { name: 'Now' })
  await expect(now.getByRole('definition').first()).not.toHaveText('', { timeout: 15_000 })
  for (const figure of ['Processor', 'Memory', 'Network', 'Disk', 'Running for']) await expect(now.getByRole('term').filter({ hasText: figure })).toBeVisible()
  for (const chart of ['CPU', 'Memory', 'Disk', 'Network']) await expect(page.getByRole('heading', { name: chart, exact: true })).toBeVisible()
  await expect(page.getByRole('group', { name: 'Time range' }).getByRole('button', { name: 'Hour' })).toHaveAttribute('aria-pressed', 'true')

  // Disk usage by folder, largest first, with the clean-up hint naming the biggest.
  const folders = page.getByRole('list', { name: 'Largest folders' })
  await expect(folders.getByRole('listitem').first()).toContainText('notes')
  await expect(page.getByText(/notes is the largest folder/)).toBeVisible()

  // The timeline ends with the igloo being made.
  const events = page.getByRole('list', { name: 'Events, newest first' })
  await expect(events.getByRole('listitem').last()).toContainText('Created')

  // Hovering a chart shows the sample under the pointer; its numbers are also a table.
  const cpu = page.getByRole('img', { name: /^CPU: now/ })
  await cpu.scrollIntoViewIfNeeded()
  const box = (await cpu.boundingBox())!
  await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2)
  await expect(page.locator('.chart__tip')).toBeVisible()
  await page.mouse.move(0, 0)
  await page.getByText('CPU as a table').click()
  await expect(page.getByRole('table')).toBeVisible()
  await page.getByText('CPU as a table').click()

  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'igloo-page', project)

  // A week of samples, labelled by day.
  await page.getByRole('button', { name: 'Week' }).click()
  await expect(page.getByRole('button', { name: 'Week' })).toHaveAttribute('aria-pressed', 'true')
  await expect(page.getByRole('heading', { name: 'Network', exact: true })).toBeVisible()

  // A page opened while the igloo is stopped fills in once it runs, without a reload.
  const act = (verb: string) => page.evaluate(async (path) => (await fetch(path, { method: 'POST' })).status, `/api${new URL(page.url()).pathname}/${verb}`)
  expect(await act('stop')).toBe(202)
  await expect(page.locator('.igloo-page__head')).toContainText('Stopped', { timeout: 20_000 })
  await page.reload()
  await expect(page.getByText('Disk usage by folder shows while the igloo is running.')).toBeVisible()
  expect(await act('start')).toBe(202)
  await expect(page.locator('.igloo-page__head')).toContainText('Running', { timeout: 20_000 })
  await expect(folders.getByRole('listitem').first()).toContainText('notes')

  // Report a problem starts with this igloo, and shows what would be sent (spec §13.5).
  await page.getByRole('main').getByRole('button', { name: 'Report a problem' }).click()
  const report = page.getByRole('dialog', { name: 'Report a problem' })
  await expect(report.getByRole('combobox', { name: 'About' }).locator('option:checked')).toHaveText(name)
  await expect(report.locator('[data-tour="report-diagnostics"]')).toContainText(name)
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  await report.getByRole('button', { name: 'Cancel' }).click()

  await page.evaluate(async (name) => {
    const { igloos } = (await (await fetch('/api/igloos')).json()) as { igloos: { id: string; name: string }[] }
    for (const i of igloos.filter((i) => i.name === name)) await fetch(`/api/igloos/${i.id}?confirm=${i.name}`, { method: 'DELETE' })
  }, name)
})

test('an unknown igloo says so', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Maya Moore')
  await page.goto('/igloos/00000000-0000-4000-8000-000000000000')
  await expect(page.getByRole('heading', { name: 'No such igloo' })).toBeVisible()
  await expect(page.getByRole('link', { name: 'Dashboard' }).first()).toBeVisible()
})
