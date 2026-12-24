import type { Page } from '@playwright/test'
import { expect, overflow, scan, settled, signInAs, test } from './helpers'

const shot = async (page: Page, name: string, project: string) => {
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/${name}-${project}.png`, fullPage: true })
}

test('a policy admin adds, changes and deletes a package registry', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  const name = `Nexus PyPI ${project}`
  await signInAs(page, 'Microsoft', 'Frank Foster')
  await page.getByRole('link', { name: 'Admin', exact: true }).click()
  await page.getByRole('navigation', { name: 'Admin' }).getByRole('link', { name: 'Package registries' }).click()
  await expect(page.getByRole('heading', { name: 'Package registries', level: 1 })).toBeVisible()
  // An earlier run that stopped half way may have left the registry.
  const left = page.getByRole('list', { name: 'Package registries' }).getByRole('link', { name, exact: true })
  if (await left.isVisible()) {
    await left.click()
    await page.getByRole('button', { name: 'Delete' }).click()
    await page.getByRole('dialog').getByRole('button', { name: 'Delete registry' }).click()
    await expect(page.getByRole('heading', { name: 'Package registries', level: 1 })).toBeVisible()
  }

  await page.getByRole('link', { name: 'New registry' }).click()
  await expect(page.getByRole('heading', { name: 'New registry' })).toBeVisible()
  await page.getByRole('textbox', { name: 'Name', exact: true }).fill(name)
  await expect(page.getByRole('textbox', { name: 'ID' })).toHaveValue(`nexus-pypi-${project}`)
  await expect(page.getByRole('combobox', { name: 'Package manager' })).toHaveValue('pip')
  // Credentials in the address are refused beside the field.
  await page.getByRole('textbox', { name: 'Address' }).fill('https://me:pw@nexus.firm.example/repository/pypi/simple/')
  await page.getByRole('combobox', { name: 'Credentials' }).selectOption({ label: 'User name and password' })
  await page.getByRole('textbox', { name: 'Name in the secrets store' }).fill('nexus-pypi-creds')
  await page.getByRole('button', { name: 'Create registry' }).click()
  await expect(page.getByRole('textbox', { name: 'Address' })).toHaveAttribute('aria-invalid', 'true')
  await page.getByRole('textbox', { name: 'Address' }).fill('https://nexus.firm.example/repository/pypi/simple/')
  await expect(page.getByRole('textbox', { name: 'Address' })).not.toHaveAttribute('aria-invalid')
  await page.getByRole('textbox', { name: 'Notes' }).fill('Mirrors pypi.org for every team')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'package-registry-editor', project)
  await page.getByRole('button', { name: 'Create registry' }).click()

  // Saved: the page shows it, read-only until Edit.
  await expect(page.getByRole('heading', { name, level: 1 })).toBeVisible()
  await expect(page.getByText('User name and password, from nexus-pypi-creds in the secrets store')).toBeVisible()
  await expect(page.getByText('Version 1')).toBeVisible()

  // Turned off: the badge says so.
  await page.getByRole('button', { name: 'Edit' }).click()
  await page.getByRole('checkbox', { name: 'Enabled' }).uncheck()
  await page.getByRole('button', { name: 'Save registry' }).click()
  await expect(page.getByText('Version 2')).toBeVisible()
  await expect(page.getByRole('main').getByText('Disabled')).toBeVisible()

  // In the list, then deleted.
  await page.getByRole('link', { name: 'All package registries' }).click()
  const row = page.getByRole('list', { name: 'Package registries' }).getByRole('listitem').filter({ hasText: name })
  await expect(row).toContainText('nexus.firm.example')
  await expect(row).toContainText('Disabled')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'package-registries', project)
  await row.getByRole('link', { name }).click()
  await page.getByRole('button', { name: 'Delete' }).click()
  await page.getByRole('dialog', { name: `Delete ${name}` }).getByRole('button', { name: 'Delete registry' }).click()
  await expect(page.getByRole('list', { name: 'Package registries' }).or(page.getByText('No package registries yet'))).toBeVisible()
  await expect(page.getByRole('main')).not.toContainText(name)
})

test('a policy admin tests a registry’s connection', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  const name = `Local index ${project}`
  await signInAs(page, 'Microsoft', 'Frank Foster')
  await page.goto('/admin/package-registries/new')
  await page.getByRole('textbox', { name: 'Name', exact: true }).fill(name)
  // Iglu itself stands in for a registry: it answers over plain http.
  await page.getByRole('textbox', { name: 'Address' }).fill(new URL('/simple/', page.url()).href)
  await page.getByRole('checkbox', { name: 'Trusted host' }).check()
  await page.getByRole('button', { name: 'Create registry' }).click()
  await expect(page.getByRole('heading', { name, level: 1 })).toBeVisible()

  await page.getByRole('button', { name: 'Test connection' }).click()
  const result = page.getByRole('region', { name: 'Connection' }).getByRole('status')
  await expect(result).toContainText('Reachable')
  await expect(result).toContainText(/HTTP \d{3}/)
  await expect(result).toContainText('/simple/pip/')
  // Iglu has no pip index there, so the page says the answer was not one.
  await expect(result).toContainText('not with its index')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'package-registry-test', project)

  await page.getByRole('button', { name: 'Delete' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Delete registry' }).click()
  await expect(page.getByRole('heading', { name: 'Package registries', level: 1 })).toBeVisible()
})

test('an auditor reads package registries but cannot change them', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Erin Evans')
  await page.goto('/admin/package-registries')
  await expect(page.getByRole('heading', { name: 'Package registries', level: 1 })).toBeVisible()
  await expect(page.getByRole('link', { name: 'New registry' })).toHaveCount(0)
  const first = page.getByRole('list', { name: 'Package registries' }).getByRole('link').first()
  if (await first.isVisible()) {
    await first.click()
    await expect(page.getByRole('button', { name: 'Test connection' })).toHaveCount(0)
  }
})

test('someone without policies.read is told so', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Dave Diaz')
  await page.goto('/admin/package-registries')
  await expect(page.getByText('You don’t have access to package registries')).toBeVisible()
})
