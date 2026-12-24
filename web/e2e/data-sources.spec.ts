import type { Page } from '@playwright/test'
import { expect, overflow, scan, settled, signInAs, test } from './helpers'

const shot = async (page: Page, name: string, project: string) => {
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/${name}-${project}.png`, fullPage: true })
}

const clean = async (page: Page) => {
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
}

test('a policy admin finds, tests, adds and deletes a data source', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  const name = `Risk mart ${project}`
  const slug = `risk-mart-${project}`
  await signInAs(page, 'Microsoft', 'Frank Foster')
  // A source left by an earlier run that stopped half way would clash.
  await page.goto('/admin/data-sources')
  await page.evaluate((s) => fetch(`/api/admin/data-sources/${s}`, { method: 'DELETE' }), slug)
  await page.reload()

  // The list: environment, classification and owners at a glance, and a filter.
  await expect(page.getByRole('heading', { name: 'Data sources', level: 1 })).toBeVisible()
  const list = page.getByRole('list', { name: 'Data sources' })
  const prod = list.getByRole('listitem').filter({ hasText: 'Trades PROD' })
  await expect(prod).toContainText('PROD')
  await expect(prod).toContainText('restricted')
  await expect(prod).toContainText('Fiona Fox')
  await page.getByRole('combobox', { name: 'Environment' }).selectOption('uat')
  await expect(list.getByRole('link', { name: 'Trades UAT' })).toBeVisible()
  await expect(list.getByRole('link', { name: 'Trades PROD' })).toBeHidden()
  await page.getByRole('combobox', { name: 'Environment' }).selectOption('')
  await clean(page)
  await shot(page, 'data-sources', project)

  // One source: its facts, a connection test and who has access.
  await list.getByRole('link', { name: 'Trades PROD' }).click()
  await expect(page.getByRole('heading', { name: 'Trades PROD', level: 1 })).toBeVisible()
  await expect(page.locator('[data-tour="data-source-facts"]')).toContainText('trades-prod.firm.example')
  await page.getByRole('button', { name: 'Test connection' }).click()
  await expect(page.getByRole('list', { name: 'Test results' }).getByRole('listitem').first()).toBeVisible()
  await expect(page.getByRole('heading', { name: 'Who has access' })).toBeVisible()
  await clean(page)
  await shot(page, 'data-source', project)

  // A new source: the server's refusal lands beside the field it names.
  await page.goto('/admin/data-sources')
  await page.getByRole('link', { name: 'New data source' }).click()
  await page.getByRole('textbox', { name: 'Name', exact: true }).fill(name)
  await expect(page.getByRole('textbox', { name: 'Slug' })).toHaveValue(slug)
  await page.getByRole('textbox', { name: 'Host' }).fill('risk.db.firm.example')
  await page.getByRole('textbox', { name: 'Database' }).fill('Risk')
  await page.getByRole('button', { name: 'Create data source' }).click()
  const secret = page.getByRole('textbox', { name: 'Name in the secrets store, read', exact: true })
  await expect(secret).toHaveAttribute('aria-invalid', 'true')
  await secret.fill('risk-mart-reader')
  await clean(page)
  await shot(page, 'data-source-editor', project)
  await page.getByRole('button', { name: 'Create data source' }).click()

  // Saved, then deleted.
  await expect(page.getByRole('heading', { name, level: 1 })).toBeVisible()
  await expect(page.locator('[data-tour="data-source-facts"]')).toContainText('risk.db.firm.example')
  await page.getByRole('button', { name: 'Delete' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Delete data source' }).click()
  await expect(page.getByRole('heading', { name: 'Data sources', level: 1 })).toBeVisible()
  await expect(page.getByRole('list', { name: 'Data sources' }).getByRole('link', { name })).toBeHidden()
})

test('an owner without the catalogue still sees who has access to their source', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Fiona Fox')
  await page.goto('/admin/data-sources/trades-prod')
  await expect(page.getByRole('heading', { name: 'Who has access' })).toBeVisible()
  await expect(page.getByRole('button', { name: 'Edit' })).toBeHidden()
  await clean(page)
})

test('an auditor reads who can reach which data, filters it and downloads it', async ({ page }, testInfo) => {
  // Maya, an analyst, signs in once so Iglu knows her; a rule gives her Trades UAT.
  await signInAs(page, 'Microsoft', 'Maya Moore')
  await page.getByRole('button', { name: 'Sign out' }).click()
  await signInAs(page, 'Microsoft', 'Erin Evans')
  await page.goto('/admin/data-sources')
  await page.getByRole('link', { name: 'Access report' }).click()
  await expect(page.getByRole('heading', { name: 'Data access report', level: 1 })).toBeVisible()
  const uat = page.getByRole('list', { name: 'People who can reach Trades UAT' })
  await expect(uat.getByRole('listitem').filter({ hasText: 'Maya Moore' })).toContainText('Policy Analyst-Notebook')
  await clean(page)
  await shot(page, 'data-access-report', testInfo.project.name)

  await page.getByRole('combobox', { name: 'Environment' }).selectOption('prod')
  await expect(uat).toBeHidden()
  const csv = page.getByRole('link', { name: 'Download CSV' })
  await expect(csv).toHaveAttribute('href', '/api/admin/data-access-report?environment=prod&format=csv')
  const file = await page.request.get((await csv.getAttribute('href')) ?? '')
  expect(file.status()).toBe(200)
  expect(file.headers()['content-type']).toContain('text/csv')
})
