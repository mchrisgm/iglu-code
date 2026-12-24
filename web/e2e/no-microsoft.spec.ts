import type { Page } from '@playwright/test'
import { clientAddress, expect, overflow, scan, settled, signInAs, test } from './helpers'

// A firm with no Microsoft at all: OpenID Connect for the company, GitHub for
// code (extension spec §38, §41.3 criteria 2 and 13).

const sound = async (page: Page) => {
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
}

const signIn = async (page: Page, person: string) => {
  await signInAs(page, 'Firm ID', person)
  await expect(page.getByRole('button', { name: 'Sign out', exact: true })).toBeVisible()
}

test('every admin page opens for an admin, and nothing fails on the way', async ({ page, context }, testInfo) => {
  test.skip(testInfo.project.name !== 'desktop', 'The same pages at another width: their own specs have those.')
  test.setTimeout(180_000)
  await page.goto('/sign-in')
  await expect(page.getByRole('link', { name: /^Sign in with/ })).toHaveText([/Firm ID/, /GitHub/])
  await signIn(page, 'Carol Clark')
  await page.getByRole('link', { name: 'Admin', exact: true }).click()
  await expect(page.getByRole('link', { name: 'Assignments' })).toBeVisible()
  const pages = await page.locator('a[href^="/admin/"]').evaluateAll((links) => [...new Set(links.map((a) => a.getAttribute('href') ?? ''))])
  expect(pages.length).toBeGreaterThan(30)

  const failed: string[] = []
  page.on('response', (r) => {
    if (r.status() >= 400) failed.push(`${page.url()}: ${r.status()} ${r.url()}`)
  })
  for (const [i, path] of pages.entries()) {
    // Requests are limited for each address.
    if (i % 5 === 0) await context.setExtraHTTPHeaders({ 'X-Forwarded-For': clientAddress(`${testInfo.testId} ${i}`) })
    await page.goto(path, { waitUntil: 'networkidle' })
    await expect(page.getByRole('heading', { level: 1 }), path).toBeVisible()
    await expect(page.getByText(/^Unable to|don’t have access/), path).toHaveCount(0)
  }
  expect(failed).toEqual([])
})

test('an admin reads why Azure DevOps is off and is offered nothing that needs it', async ({ page }, testInfo) => {
  await signIn(page, 'Carol Clark')
  await page.goto('/admin/repo-locations')
  const why = page.locator('[data-tour="no-azure-devops"]')
  await expect(why).toContainText('set the Microsoft tenant ID and application ID in Identity & sessions and IGLU_ENTRA_CLIENT_SECRET')
  await sound(page)
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/no-azure-devops-${testInfo.project.name}.png` })
  await page.goto('/admin/repo-locations/new')
  await expect(page.getByRole('combobox', { name: 'Provider' }).getByRole('option')).toHaveText(['GitHub'])
  await page.goto('/admin/settings/source_control')
  await expect(why).toBeVisible()

  await page.goto('/admin/data-sources')
  await expect(page.getByRole('listitem').filter({ hasText: 'risk-azure-sql' })).toContainText('Needs a Microsoft account')
  await page.getByRole('link', { name: 'Risk (Azure SQL)' }).click()
  await expect(page.locator('[data-tour="data-source-needs-microsoft"]')).toContainText('Nobody can attach this source')
  await sound(page)
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/data-source-needs-microsoft-${testInfo.project.name}.png` })
  await page.goto('/admin/data-sources/new')
  await page.getByRole('combobox', { name: 'Type' }).selectOption({ label: 'SQL Server' })
  await expect(page.getByRole('checkbox', { name: /service account/i })).toBeVisible()
  await expect(page.getByText(/entra/i)).toHaveCount(0)
})

test('a person sees GitHub only, and which data they cannot open', async ({ page }, testInfo) => {
  // A developer, whose rules open Risk (Azure SQL) with an Entra token.
  await signIn(page, 'Alice Adams')
  for (const path of ['/repos', '/projects', '/profile']) {
    await page.goto(path, { waitUntil: 'networkidle' })
    await expect(page.getByRole('heading', { level: 1 }), path).toBeVisible()
    await expect(page.getByRole('main').getByText(/Microsoft|Azure|Entra/), path).toHaveCount(0)
  }
  await page.goto('/')
  await page.getByRole('button', { name: 'New igloo' }).click()
  const data = page.locator('[data-tour="new-igloo-data"]')
  const source = data.getByRole('listitem').filter({ hasText: 'Risk (Azure SQL)' })
  await expect(source).toContainText('Needs a Microsoft account, so it can’t be attached here.')
  await expect(source.getByRole('checkbox')).toHaveCount(0)
  await source.scrollIntoViewIfNeeded()
  await sound(page)
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/new-igloo-needs-microsoft-${testInfo.project.name}.png` })
})
