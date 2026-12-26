import type { Page } from '@playwright/test'
import { expect, overflow, scan, settled, signInAs, test } from './helpers'

const shot = async (page: Page, name: string, project: string) => {
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/${name}-${project}.png`, fullPage: true })
}

test('an admin adds an AI provider to the catalogue', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  // Providers have no delete (spec §12.11: turn one off instead), so each run makes its own.
  const name = `Model lab ${project} ${Date.now()}`
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.getByRole('link', { name: 'Admin', exact: true }).click()
  await page.getByRole('navigation', { name: 'Admin' }).getByRole('link', { name: 'AI providers' }).click()
  await expect(page.getByRole('heading', { name: 'AI providers', level: 1 })).toBeVisible()
  const list = page.getByRole('list', { name: 'AI providers' })
  await expect(list).toContainText('Firm AI gateway')
  await expect(list).toContainText('Through the firm’s gateway')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'ai-providers', project)

  await page.getByRole('link', { name: 'New provider' }).click()
  await page.getByRole('textbox', { name: 'Name' }).fill(name)
  await page.getByRole('textbox', { name: 'Domains' }).fill('https://models.example')
  await page.getByRole('textbox', { name: 'Editor extensions' }).fill('modellab.assistant')
  await page.getByRole('textbox', { name: 'Data terms link' }).fill('https://models.example/terms')
  // The server names the bad field; the form keeps everything.
  await page.getByRole('button', { name: 'Create provider' }).click()
  await expect(page.getByRole('alert')).toContainText('is not a domain')
  await page.getByRole('textbox', { name: 'Domains' }).fill('api.models.example\n*.cdn.models.example')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'ai-provider-editor', project)
  await page.getByRole('button', { name: 'Create provider' }).click()

  await expect(page.getByRole('heading', { name, level: 1 })).toBeVisible()
  await expect(page.getByText('Version 1')).toBeVisible()
  await expect(page.getByRole('list', { name: 'Domains it opens' }).getByRole('listitem')).toHaveText(['api.models.example', '*.cdn.models.example'])
  await expect(page.getByRole('list', { name: 'Extensions it allows' })).toContainText('modellab.assistant')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'ai-provider', project)
})

test('an auditor reads AI providers but cannot change them', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Erin Evans')
  await page.goto('/admin/ai-providers/github-copilot')
  await expect(page.getByRole('heading', { name: 'GitHub Copilot', level: 1 })).toBeVisible()
  await expect(page.getByRole('button', { name: 'Edit' })).toHaveCount(0)
  await expect(page.getByRole('list', { name: 'Extensions it allows' })).toContainText('github.copilot-chat')
})

test('an admin reads how much each igloo used each AI provider', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.goto('/admin/ai-providers')
  await page.getByRole('main').getByRole('link', { name: 'Usage' }).click()
  await expect(page.getByRole('heading', { name: 'AI usage', level: 1 })).toBeVisible()
  // The mock seeds two weeks of gateway traffic from one of Alice's igloos.
  const totals = page.getByRole('list', { name: 'Usage by provider' })
  await expect(totals).toContainText('Firm AI gateway')
  await expect(totals).toContainText('1 igloo')
  const days = page.getByRole('list', { name: 'Usage by igloo and day' }).getByRole('listitem')
  await expect(days).toHaveCount(14)
  await page.getByLabel('Period').selectOption('7')
  // Six when midnight UTC has passed since the mock was seeded: the new day has no traffic.
  await expect(async () => expect([6, 7]).toContain(await days.count())).toPass({ timeout: 5000 })
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'ai-usage', project)
})
