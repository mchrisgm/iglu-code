import type { Page } from '@playwright/test'
import { expect, scan, signInAs, test } from './helpers'

// A POST from the page's own origin, as the browser sends it.
const exportBundle = (page: Page, data: object) => page.request.post('/api/admin/export', { data, headers: { Origin: new URL(page.url()).origin } })

test('an auditor downloads a signed configuration bundle', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Erin Evans')
  await expect(page.getByRole('button', { name: 'Sign out' })).toBeVisible()
  const bundle = await exportBundle(page, { settings: ['all'], kinds: ['policies'] })
  expect(bundle.status()).toBe(200)
  expect(bundle.headers()['content-type']).toBe('application/zip')
  const body = await bundle.body()
  expect(body.subarray(0, 2).toString()).toBe('PK') // a zip file
  expect(body.includes('manifest.sig')).toBe(true)
  const kinds = ['groups', 'roles', 'role_assignments', 'egress_sets', 'package_registries', 'package_profiles', 'ca_bundles', 'secrets', 'templates', 'access_reviews']
  const everything = await exportBundle(page, { settings: ['all'], kinds: ['policies', ...kinds] })
  expect(everything.status()).toBe(200)
  expect((await everything.body()).includes('templates/')).toBe(true) // mock mode registers a template

  await signInAs(page, 'Microsoft', 'Dave Diaz')
  expect((await exportBundle(page, { settings: ['all'] })).status()).toBe(403)
})

test('an auditor exports one group, with its entitlements, and a settings category as YAML', async ({ page }, { project }) => {
  await signInAs(page, 'Microsoft', 'Erin Evans')
  await page.goto('/admin/groups')
  await page.getByRole('link', { name: 'Everyone' }).first().click()
  const exportLink = page.getByRole('link', { name: 'Export as YAML' })
  await expect(exportLink).toBeVisible()
  expect((await scan(page)).violations).toEqual([])
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/export-group-${project.name}.png` })
  const [download] = await Promise.all([page.waitForEvent('download'), page.getByRole('link', { name: 'Export with entitlements' }).click()])
  expect(download.suggestedFilename()).toBe('everyone.yaml')
  const group = await page.request.get((await exportLink.getAttribute('href')) + '?entitlements=true')
  const text = await group.text()
  expect(text).toContain('slug: everyone')
  expect(text).toContain('entitlements:')

  await page.goto('/admin/settings/config_export_import')
  await expect(page.getByRole('heading', { name: 'Configuration export & import' })).toBeVisible()
  const settings = page.getByRole('link', { name: 'Export as YAML' })
  await expect(settings).toHaveAttribute('href', '/api/admin/settings/config_export_import/export')
  expect((await scan(page)).violations).toEqual([])
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/export-settings-category-${project.name}.png` })
  expect((await page.request.get('/api/admin/settings/config_export_import/export')).status()).toBe(200)
})

test('a person exports their own configuration from Profile', async ({ page }, { project }) => {
  await signInAs(page, 'Microsoft', 'Pete Park')
  await page.goto('/profile')
  const button = page.getByRole('link', { name: 'Export my configuration' })
  await button.scrollIntoViewIfNeeded()
  await expect(button).toBeVisible()
  expect((await scan(page)).violations).toEqual([])
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/export-my-configuration-${project.name}.png` })
  const bundle = await page.request.get('/api/me/export')
  expect(bundle.status()).toBe(200)
  expect((await bundle.body()).includes('manifest.sig')).toBe(true)
})
