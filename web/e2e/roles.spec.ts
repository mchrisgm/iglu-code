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
