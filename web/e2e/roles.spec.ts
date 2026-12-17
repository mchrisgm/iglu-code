import { expect, overflow, scan, settled, signInAs, test } from './helpers'

const shot = async (page: import('@playwright/test').Page, name: string, project: string) => {
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/${name}-${project}.png`, fullPage: true })
}

test('an admin reads the roles and what one of them gives', async ({ page }, testInfo) => {
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.getByRole('link', { name: 'Admin', exact: true }).click()
  await expect(page).toHaveURL(/\/admin\/roles$/)
  await expect(page.getByRole('heading', { name: 'Roles & admins', level: 1 })).toBeVisible()

  const roles = page.getByRole('list', { name: 'Roles' }).getByRole('listitem')
  const security = roles.filter({ has: page.getByRole('link', { name: 'security', exact: true }) })
  await expect(security).toContainText('Built-in')
  await expect(security).toContainText('Inherits from helpdesk')
  await expect(security).toContainText('27 permissions, 16 inherited')
  await expect(roles.filter({ has: page.getByRole('link', { name: 'viewer', exact: true }) })).toContainText('7 permissions')

  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'roles', testInfo.project.name)

  await security.getByRole('link', { name: 'security', exact: true }).click()
  await expect(page.getByRole('heading', { name: 'security', level: 1 })).toBeVisible()
  const igloos = page.getByRole('list', { name: 'Igloos' }).getByRole('listitem')
  await expect(igloos.filter({ hasText: 'igloos.quarantine' })).toContainText('Own')
  await expect(igloos.filter({ hasText: 'igloos.control' })).toContainText('Inherited from helpdesk')
  await expect(page.getByRole('list', { name: 'System' }).getByRole('listitem')).toContainText('Inherited from viewer')

  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'role', testInfo.project.name)

  // The parent is a link to its own page, and there is a way back to the list.
  await page.getByRole('link', { name: 'helpdesk', exact: true }).click()
  await expect(page.getByRole('heading', { name: 'helpdesk', level: 1 })).toBeVisible()
  await page.getByRole('link', { name: 'All roles' }).click()
  await expect(page.getByRole('heading', { name: 'Roles & admins', level: 1 })).toBeVisible()
})

test('a person with no role is not offered Admin, and is told why the page is closed to them', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Dave Diaz')
  await expect(page.getByRole('heading', { name: 'Dashboard' })).toBeVisible()
  await expect(page.getByRole('link', { name: 'Admin', exact: true })).toHaveCount(0)

  await page.goto('/admin/roles')
  await expect(page.getByRole('heading', { name: 'You don’t have access to roles' })).toBeVisible()
  await expect(page.getByRole('alert')).toContainText('roles.read')
})

test('a role that does not exist says so and leads back to the list', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Erin Evans')
  await page.goto('/admin/roles/00000000-0000-4000-8000-000000000000')
  await expect(page.getByRole('heading', { name: 'No such role' })).toBeVisible()
  await page.getByRole('link', { name: 'All roles' }).first().click()
  await expect(page.getByRole('list', { name: 'Roles' })).toBeVisible()
})

test('a ROLE_MAP that no longer matches is flagged on both tabs, and only then', async ({ page }, testInfo) => {
  await signInAs(page, 'Microsoft', 'Erin Evans') // auditor: reads roles
  await page.goto('/admin/roles')
  await expect(page.getByRole('list', { name: 'Roles' })).toBeVisible()
  await expect(page.getByText('ROLE_MAP is out of date')).toHaveCount(0)

  // The demo's ROLE_MAP matches its assignments, so the server's answer is played.
  await page.route('**/api/admin/role-map', (route) => route.fulfill({ json: { differs: true } }))
  await page.reload()
  const banner = page.locator('[data-tour="role-map-banner"]')
  await expect(banner).toContainText('ROLE_MAP is out of date')
  await expect(banner).toContainText('The assignments in Iglu are the ones that count')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/role-map-banner-${testInfo.project.name}.png` })

  await page.getByRole('link', { name: 'Assignments' }).click()
  await expect(page.getByRole('list', { name: 'Assignments' })).toBeVisible()
  await expect(banner).toBeVisible()
})
