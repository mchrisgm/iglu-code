import type { Page } from '@playwright/test'
import { expect, overflow, scan, settled, signInAs, test } from './helpers'

const shot = async (page: Page, name: string, project: string) => {
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/${name}-${project}.png`, fullPage: true })
}

test('a policy admin adds a secret to the catalogue, gives it an owner, and removes it', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  const name = `Trades API ${project}`
  const id = `trades-api-${project}`
  const envVar = `TRADES_API_${project.toUpperCase().replace(/-/g, '_')}`
  await signInAs(page, 'Microsoft', 'Frank Foster')
  await page.goto('/admin/ca-bundles')
  await page.getByRole('navigation', { name: 'Admin' }).getByRole('link', { name: 'Secrets' }).click()
  await expect(page.getByRole('heading', { name: 'Secrets', level: 1 })).toBeVisible()
  // The mock's catalogue lists by name, with the variable and classification.
  const seeded = page.getByRole('list', { name: 'Secrets' }).getByRole('listitem').filter({ hasText: 'Market data API key' })
  await expect(seeded).toContainText('MARKET_DATA_KEY')
  await expect(seeded).toContainText('Restricted')
  // An earlier run that stopped half way may have left the entry.
  const left = page.getByRole('list', { name: 'Secrets' }).getByRole('link', { name, exact: true })
  if (await left.isVisible()) {
    await left.click()
    await page.getByRole('button', { name: 'Delete' }).click()
    await page.getByRole('dialog').getByRole('button', { name: 'Delete secret' }).click()
    await expect(page.getByRole('heading', { name: 'Secrets', level: 1 })).toBeVisible()
  }
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'secrets', project)

  await page.getByRole('link', { name: 'New secret' }).click()
  await page.getByRole('textbox', { name: 'Name', exact: true }).fill(name)
  await expect(page.getByRole('textbox', { name: 'ID' })).toHaveValue(id)
  await expect(page.getByRole('textbox', { name: 'Variable' })).toHaveValue(envVar)
  // A variable the igloo sets itself is refused beside the field.
  const variable = page.getByRole('textbox', { name: 'Variable' })
  await variable.fill('PATH')
  await page.getByRole('textbox', { name: 'Name in the secrets store' }).fill('trades-api-key')
  await page.getByRole('textbox', { name: 'Description' }).fill('The trade capture API, for the desk’s notebooks.')
  await page.getByRole('searchbox', { name: 'Find a person' }).fill('Carol')
  await page.getByRole('combobox', { name: 'Owner' }).selectOption({ label: 'Carol Clark' })
  await page.getByRole('combobox', { name: 'Classification' }).selectOption('confidential')
  await page.getByRole('button', { name: 'Create secret' }).click()
  await expect(variable).toHaveAttribute('aria-invalid', 'true')
  await variable.fill(envVar)
  await expect(variable).not.toHaveAttribute('aria-invalid')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'secret-editor', project)
  await page.getByRole('button', { name: 'Create secret' }).click()

  // Saved: the page shows names, never a value.
  await expect(page.getByRole('heading', { name, level: 1 })).toBeVisible()
  const facts = page.getByRole('main').locator('dl')
  await expect(facts).toContainText('trades-api-key')
  await expect(facts).toContainText('Carol Clark')
  await expect(page.getByRole('main')).toContainText('Confidential')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'secret', project)

  // The owner keeps its name when the entry is edited again.
  await page.getByRole('button', { name: 'Edit' }).click()
  await expect(page.getByRole('combobox', { name: 'Owner' })).toHaveValue(/.+/)
  await expect(page.getByRole('combobox', { name: 'Owner' }).locator('option:checked')).toHaveText('Carol Clark')
  await page.getByRole('button', { name: 'Discard' }).click()

  await page.getByRole('button', { name: 'Delete' }).click()
  await expect(page.getByRole('dialog')).toContainText(`Igloos stop getting ${envVar}`)
  await page.getByRole('dialog').getByRole('button', { name: 'Delete secret' }).click()
  await expect(page.getByRole('heading', { name: 'Secrets', level: 1 })).toBeVisible()
  await expect(page.getByRole('main')).not.toContainText(name)
})

test('an auditor reads the secrets catalogue but cannot change it', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Erin Evans')
  await page.goto('/admin/secrets')
  await expect(page.getByRole('heading', { name: 'Secrets', level: 1 })).toBeVisible()
  await expect(page.getByRole('list', { name: 'Secrets' })).toContainText('Market data API key')
  await expect(page.getByRole('link', { name: 'New secret' })).toHaveCount(0)
})

test('someone without policies.read is told so', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Dave Diaz')
  await page.goto('/admin/secrets')
  await expect(page.getByText('You don’t have access to the secrets catalogue')).toBeVisible()
})
