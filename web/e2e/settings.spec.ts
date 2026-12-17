import type { Page } from '@playwright/test'
import { expect, overflow, scan, settled, signInAs, test } from './helpers'

// The categories are a list of links beside the settings, and one choice above them on a phone.
async function pick(page: Page, project: string, category: string) {
  if (project === 'phone-360') await page.getByRole('combobox', { name: 'Category' }).selectOption({ label: category })
  else await page.getByRole('navigation', { name: 'Setting categories' }).getByRole('link', { name: category }).click()
  await expect(page.getByRole('heading', { name: category, level: 2 })).toBeVisible()
}

test('an auditor browses, searches and filters the settings', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  await signInAs(page, 'Microsoft', 'Erin Evans')
  await page.getByRole('link', { name: 'Admin', exact: true }).click()
  await page.getByRole('navigation', { name: 'Admin' }).getByRole('link', { name: 'Settings' }).click()
  await expect(page.getByRole('heading', { name: 'Settings', level: 1 })).toBeVisible()

  // It opens on the first category that has settings, and the address says which.
  await expect(page).toHaveURL(/\/admin\/settings\/identity_sessions$/)
  await expect(page.getByRole('heading', { name: 'Identity & sessions', level: 2 })).toBeVisible()
  const list = page.getByRole('list', { name: 'Settings' })
  const providers = list.getByRole('listitem').filter({ hasText: 'Sign-in providers' })
  await expect(providers).toContainText('identity.login_providers')
  await expect(providers).toContainText('microsoft, github')
  await expect(providers).toContainText('Two-person approval')
  await expect(list.getByRole('listitem').filter({ hasText: 'GitHub organisations' })).toContainText('None')
  // One way to change category at a time: the list of links, or on a phone the single choice.
  const nav = page.getByRole('navigation', { name: 'Setting categories' })
  if (project === 'desktop') {
    await expect(nav.getByRole('link')).toHaveCount(27)
    await expect(nav.getByRole('link', { name: 'Identity & sessions' })).toHaveAttribute('aria-current', 'page')
    await expect(page.getByRole('combobox', { name: 'Category' })).toHaveCount(0)
  } else {
    await expect(nav).toHaveCount(0)
    await expect(page.getByRole('combobox', { name: 'Category' })).toHaveValue('identity_sessions')
  }
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  if (process.env.IGLU_SCREENSHOTS === '1') {
    await page.screenshot({ path: `../docs/screenshots/settings-${project}.png`, fullPage: true })
  }

  await pick(page, project, 'Admins & roles')
  await expect(page).toHaveURL(/\/admin\/settings\/admins_roles$/)
  await expect(list.getByRole('listitem').filter({ hasText: 'Minimum number of admins' })).toContainText('admins.min_admins')
  await expect(providers).toHaveCount(0)

  // Most categories fill up as the features they control are built.
  await pick(page, project, 'General')
  await expect(page.getByText('No settings in General yet')).toBeVisible()

  // A search looks in every category and says where each setting lives.
  await page.getByRole('searchbox', { name: 'Search settings' }).fill('PROXIES')
  await expect(page.getByRole('heading', { name: 'Settings matching “PROXIES”', level: 2 })).toBeVisible()
  await expect(list.getByRole('listitem')).toHaveCount(1)
  await expect(list.getByRole('listitem')).toContainText('Trusted reverse proxies')
  await expect(list.getByRole('listitem')).toContainText('System')
  await page.getByRole('searchbox', { name: 'Search settings' }).fill('no such setting anywhere')
  await expect(page.getByText('No settings match “no such setting anywhere”')).toBeVisible()
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  await page.getByRole('button', { name: 'Clear search' }).click()
  await expect(page.getByRole('heading', { name: 'General', level: 2 })).toBeVisible()

  // The filters narrow what is listed.
  await pick(page, project, 'System')
  await expect(list.getByRole('listitem')).toHaveCount(2)
  await page.getByRole('checkbox', { name: 'Only two-person approval' }).check()
  await expect(list.getByRole('listitem')).toHaveCount(1)
  await expect(list.getByRole('listitem')).toContainText('Trusted reverse proxies')
  await page.getByRole('checkbox', { name: 'Only two-person approval' }).uncheck()
  await expect(list.getByRole('listitem')).toHaveCount(2)
  expect(await overflow(page)).toBe(0)
})

test('someone who may not see the platform has no Settings link, and the page says why', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Dave Diaz')
  await expect(page.getByRole('heading', { name: 'Dashboard' })).toBeVisible()
  await expect(page.getByRole('link', { name: 'Admin', exact: true })).toHaveCount(0)
  await page.goto('/admin/settings')
  await expect(page.getByText('You don’t have access to the settings')).toBeVisible()
})
