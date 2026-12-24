import type { Page } from '@playwright/test'
import { expect, overflow, scan, settled, signInAs, test } from './helpers'

test.use({ setup: true })

const shoot = async (page: Page, name: string, project: string) => {
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/${name}-${project}.png`, fullPage: true })
}

// Spec §29.3: the first-run setup wizard, its eight steps and the Admin card.
test('an admin works through the first-run setup wizard', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  // Each project confirms its own step, since the two share one install.
  const mine = project === 'desktop' ? 'Review the security defaults' : 'Connect Proxmox and run the network verification'
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.evaluate(() => localStorage.setItem('iglu.setup-opened', '1'))
  await page.goto('/admin/roles')
  const card = page.getByRole('status').filter({ hasText: /Setup: \d of 8 done/ })
  await expect(card).toBeVisible()
  await card.getByRole('link', { name: 'Continue setup' }).click()

  await expect(page.getByRole('heading', { name: 'Set up Iglu', level: 1 })).toBeVisible()
  const steps = page.getByRole('listitem').filter({ has: page.getByRole('heading', { level: 2 }) })
  await expect(steps).toHaveCount(8)
  const step = page.getByRole('listitem').filter({ has: page.getByRole('heading', { name: mine }) })
  if (await step.getByRole('button', { name: 'Reopen' }).isVisible()) await step.getByRole('button', { name: 'Reopen' }).click()
  await step.getByRole('button', { name: 'Mark done' }).click()
  await expect(step.getByText('Done', { exact: true })).toBeVisible()

  // The web zone is tested from here, and the result stays on the step.
  const zone = page.getByRole('listitem').filter({ has: page.getByRole('heading', { name: 'Set the web zone and test DNS and TLS' }) })
  await zone.getByRole('button', { name: 'Test DNS and TLS' }).click()
  await expect(zone.getByText(/^Last test:/)).toBeVisible()

  // The starter set is shown as an import before anything changes.
  const config = page.getByRole('listitem').filter({ has: page.getByRole('heading', { name: /Import a configuration/ }) })
  if (await config.getByRole('button', { name: 'Use the starter set' }).isVisible()) {
    await config.getByRole('button', { name: 'Use the starter set' }).click()
    await expect(config.getByText(/“Developers” and “Analysts” groups owned by you/)).toBeVisible()
  }
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shoot(page, 'setup-wizard', project)

  await step.getByRole('button', { name: 'Reopen' }).click()
  await expect(step.getByText('To do', { exact: true })).toBeVisible()
})

test('the admin pages stop asking about setup once it is finished', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await expect(page.getByRole('heading', { name: 'Dashboard', level: 1 })).toBeVisible()
  let asked = 0
  await page.route('**/api/admin/setup', (route) => {
    asked++
    return route.fulfill({ json: { steps: [], done: 8, total: 8, started: true, finished: true } })
  })
  await page.goto('/admin/roles')
  await expect(page.getByRole('heading', { name: 'Roles', level: 1 })).toBeVisible()
  await expect.poll(() => asked).toBe(1)
  const admin = page.getByRole('navigation', { name: 'Admin' })
  for (const name of ['Groups', 'Policies']) {
    await admin.getByRole('link', { name, exact: true }).click()
    await expect(page.getByRole('heading', { name, level: 1 })).toBeVisible()
  }
  await settled(page)
  expect(asked).toBe(1)
})
