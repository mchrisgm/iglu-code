import { readFileSync } from 'node:fs'
import type { Page } from '@playwright/test'
import { expect, overflow, scan, settled, signInAs, test } from './helpers'

// A test-only self-signed CA certificate; its key was never kept.
const firmRoot = readFileSync(new URL('./fixtures/firm-root-ca.crt', import.meta.url), 'utf8')

const shot = async (page: Page, name: string, project: string) => {
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/${name}-${project}.png`, fullPage: true })
}

const removeIfLeft = async (page: Page, list: string, name: string, button: string) => {
  // Wait for the list, or its empty state, before looking for what was left.
  await expect(page.getByRole('list', { name: list }).or(page.getByText(`No ${list.toLowerCase()} yet`, { exact: false }))).toBeVisible()
  const left = page.getByRole('list', { name: list }).getByRole('link', { name, exact: true })
  if (await left.isVisible()) {
    await left.click()
    await page.getByRole('button', { name: 'Delete' }).click()
    await page.getByRole('dialog').getByRole('button', { name: button }).click()
    await expect(page.getByRole('heading', { name: list, level: 1 })).toBeVisible()
  }
}

test('a policy admin adds a CA bundle and points a registry at it', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  const name = `Firm root ${project}`
  const registry = `Nexus npm ${project}`
  await signInAs(page, 'Microsoft', 'Frank Foster')
  // An earlier run that stopped half way may have left the registry and the bundle.
  await page.goto('/admin/package-registries')
  await expect(page.getByRole('heading', { name: 'Package registries', level: 1 })).toBeVisible()
  await removeIfLeft(page, 'Package registries', registry, 'Delete registry')
  await page.getByRole('navigation', { name: 'Admin' }).getByRole('link', { name: 'CA bundles' }).click()
  await expect(page.getByRole('heading', { name: 'CA bundles', level: 1 })).toBeVisible()
  await removeIfLeft(page, 'CA bundles', name, 'Delete CA bundle')

  await page.getByRole('link', { name: 'New CA bundle' }).click()
  await page.getByRole('textbox', { name: 'Name' }).fill(name)
  await expect(page.getByRole('textbox', { name: 'ID' })).toHaveValue(`firm-root-${project}`)
  // A private key is refused beside the field, and never kept.
  const pem = page.getByRole('textbox', { name: 'Certificates' })
  await pem.fill(firmRoot + '-----BEGIN PRIVATE KEY-----\nMC4CAQAwBQYDK2VwBCIEIA==\n-----END PRIVATE KEY-----\n')
  await page.getByRole('button', { name: 'Create CA bundle' }).click()
  await expect(pem).toHaveAttribute('aria-invalid', 'true')
  await expect(page.getByText('The bundle holds a PRIVATE KEY. Give certificates only, and never a key.')).toBeVisible()
  await pem.fill(firmRoot)
  await expect(pem).not.toHaveAttribute('aria-invalid')
  await page.getByRole('textbox', { name: 'Notes' }).fill('Root of the firm’s internal PKI')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'ca-bundle-editor', project)
  await page.getByRole('button', { name: 'Create CA bundle' }).click()

  // Saved: each certificate shows what it says about itself.
  await expect(page.getByRole('heading', { name, level: 1 })).toBeVisible()
  const cert = page.getByRole('list', { name: 'Certificates' }).getByRole('listitem')
  await expect(cert).toContainText('CN=Firm Example Root CA,O=Firm Example')
  await expect(cert).toContainText('Issued by itself')
  await expect(cert).toContainText(/SHA-256 [0-9a-f]{64}/)
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'ca-bundle', project)

  // A registry points at it.
  await page.goto('/admin/package-registries/new')
  await page.getByRole('textbox', { name: 'Name' }).fill(registry)
  await page.getByRole('combobox', { name: 'Package manager' }).selectOption('npm')
  await page.getByRole('textbox', { name: 'Address' }).fill('https://nexus.firm.example/repository/npm/')
  await page.getByRole('combobox', { name: 'CA bundle' }).selectOption({ label: name })
  await page.getByRole('button', { name: 'Create registry' }).click()
  await expect(page.getByRole('heading', { name: registry, level: 1 })).toBeVisible()
  await page.getByRole('main').getByRole('link', { name, exact: true }).click()

  // In use, so it stays; once the registry is gone, it goes.
  await expect(page.getByRole('heading', { name, level: 1 })).toBeVisible()
  await page.getByRole('button', { name: 'Delete' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Delete CA bundle' }).click()
  await expect(page.getByRole('alert')).toContainText('is used by package registries')
  await page.goto(`/admin/package-registries/nexus-npm-${project}`)
  await page.getByRole('button', { name: 'Delete' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Delete registry' }).click()
  await expect(page.getByRole('heading', { name: 'Package registries', level: 1 })).toBeVisible()
  await page.goto('/admin/ca-bundles')
  const row = page.getByRole('list', { name: 'CA bundles' }).getByRole('listitem').filter({ hasText: name })
  await expect(row).toContainText('1 certificate')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'ca-bundles', project)
  await removeIfLeft(page, 'CA bundles', name, 'Delete CA bundle')
  await expect(page.getByRole('main')).not.toContainText(name)
})

test('an auditor reads CA bundles but cannot change them', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Erin Evans')
  await page.goto('/admin/ca-bundles')
  await expect(page.getByRole('heading', { name: 'CA bundles', level: 1 })).toBeVisible()
  await expect(page.getByRole('link', { name: 'New CA bundle' })).toHaveCount(0)
})

test('someone without policies.read is told so', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Dave Diaz')
  await page.goto('/admin/ca-bundles')
  await expect(page.getByText('You don’t have access to CA bundles')).toBeVisible()
})
