import { expect, overflow, scan, settled, signInAs, test } from './helpers'

test('a session that holds a role shows the Admin mode bar', async ({ page }, testInfo) => {
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await expect(page.getByRole('heading', { name: 'Dashboard' })).toBeVisible()
  const bar = page.locator('[data-tour="admin-mode-bar"]')
  await expect(bar).toContainText('Admin mode')
  await expect(bar).toContainText('ends after at most 15 minutes without use')

  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  if (process.env.IGLU_SCREENSHOTS === '1') {
    await page.screenshot({ path: `../docs/screenshots/admin-mode-${testInfo.project.name}.png`, fullPage: true })
  }

  // It stays on every signed-in page.
  await page.getByRole('link', { name: 'Carol Clark' }).click()
  await expect(page.getByRole('heading', { name: 'Profile', level: 1 })).toBeVisible()
  await expect(bar).toBeVisible()
})

test('a session with no role shows no Admin mode bar', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Dave Diaz')
  await expect(page.getByRole('heading', { name: 'Dashboard' })).toBeVisible()
  await expect(page.locator('[data-tour="admin-mode-bar"]')).toHaveCount(0)
})
