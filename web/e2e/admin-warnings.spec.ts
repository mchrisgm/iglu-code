import { expect, overflow, scan, settled, signInAs, test } from './helpers'

test('the admin area warns on every page while too few people hold the admin role', async ({ page }, testInfo) => {
  await signInAs(page, 'Microsoft', 'Lucy Lopez') // the second admin, once Iglu knows her
  await page.getByRole('button', { name: 'Sign out', exact: true }).click()
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.goto('/admin/roles')
  await expect(page.getByRole('heading', { name: 'Roles & admins', level: 1 })).toBeVisible()
  const warning = page.locator('[data-tour="admin-warning-few_admins"]')
  await expect(warning).toHaveCount(0)

  // Two admins are needed for the real thing, and other tests rely on both, so
  // the server's answer for one admin is played back here.
  const message = 'Only 1 person holds the admin role, and Iglu needs at least 2. Give it to someone else, so losing one admin cannot lock everyone out.'
  await page.route('**/api/admin/warnings', (route) => route.fulfill({ json: { warnings: [{ code: 'few_admins', message }] } }))
  await page.goto('/admin/users')
  await expect(warning).toContainText(message)
  await page.getByRole('navigation', { name: 'Admin' }).getByRole('link', { name: 'Groups' }).click()
  await expect(warning).toBeVisible()
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  if (process.env.IGLU_SCREENSHOTS === '1') {
    await page.screenshot({ path: `../docs/screenshots/admin-warning-${testInfo.project.name}.png` })
  }
  await warning.getByRole('link', { name: 'Give the admin role' }).click()
  await expect(page).toHaveURL(/\/admin\/assignments\/new$/)
})
