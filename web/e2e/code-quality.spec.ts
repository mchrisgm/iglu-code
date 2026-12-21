import type { Page } from '@playwright/test'
import { expect, overflow, scan, settled, signInAs, test } from './helpers'

const shot = async (page: Page, name: string, project: string) => {
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/${name}-${project}.png`, fullPage: true })
}

test('an admin makes a code-quality profile and reads what igloos run', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  // Profiles have no delete (spec §12.21), so each run makes its own.
  const name = `Analysts ${project} ${Date.now()}`
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.getByRole('link', { name: 'Admin', exact: true }).click()
  await page.getByRole('navigation', { name: 'Admin' }).getByRole('link', { name: 'Code quality' }).click()
  await expect(page.getByRole('heading', { name: 'Code-quality profiles', level: 1 })).toBeVisible()
  await expect(page.getByRole('list', { name: 'Code-quality profiles' })).toContainText('Firm default')

  await page.getByRole('link', { name: 'New profile' }).click()
  await page.getByRole('textbox', { name: 'Name' }).fill(name)
  const checks = page.getByRole('group', { name: 'Checks' })
  await checks.getByRole('checkbox', { name: 'ruff check' }).check()
  await checks.getByRole('checkbox', { name: 'notebook outputs (nbstripout)' }).check()
  await checks.getByRole('checkbox', { name: 'large files' }).check()
  await page.getByRole('textbox', { name: 'Largest file allowed (KB)' }).fill('2048')
  await page.getByRole('textbox', { name: 'ruff.toml' }).fill('line-length = 120\n')
  await page.getByRole('textbox', { name: 'Prettier config' }).fill('[1, 2]')

  // The server names the bad field; the form keeps everything.
  await page.getByRole('button', { name: 'Create profile' }).click()
  await expect(page.getByRole('alert')).toContainText('The prettier config must be a JSON object')
  await page.getByRole('textbox', { name: 'Prettier config' }).fill('{ "singleQuote": true }')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'code-quality-editor', project)
  await page.getByRole('button', { name: 'Create profile' }).click()

  // Saved: the checks in their running order and the exact pre-commit config.
  await expect(page.getByRole('heading', { name, level: 1 })).toBeVisible()
  await expect(page.getByText('Version 1')).toBeVisible()
  await expect(page.getByRole('list', { name: 'Checks in the order they run' }).getByRole('listitem')).toContainText(['ruff check', 'notebook outputs (nbstripout)', 'large files'])
  const run = page.getByRole('region', { name: 'What igloos run' })
  await expect(run).toContainText('repo: local')
  await expect(run).toContainText('check-added-large-files --maxkb=2048')
  await expect(run).not.toContainText('prettier --check')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'code-quality-profile', project)
})

test('an auditor reads profiles but cannot change them', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Erin Evans')
  await page.goto('/admin/code-quality/firm')
  await expect(page.getByRole('heading', { name: 'Firm default', level: 1 })).toBeVisible()
  await expect(page.getByRole('button', { name: 'Edit' })).toHaveCount(0)
  await expect(page.getByRole('region', { name: 'What igloos run' })).toContainText('gitleaks git --pre-commit --staged')
})

test('an auditor sees blocked commits by group and week', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  // The mock seeds a few weeks of blocks for Alice; signing in puts her in Developers through its Entra link.
  await signInAs(page, 'Microsoft', 'Alice Adams')
  await page.context().clearCookies()
  await signInAs(page, 'Microsoft', 'Erin Evans')
  await page.goto('/admin/code-quality')
  await page.getByRole('link', { name: 'Blocked commits' }).click()
  await expect(page.getByRole('heading', { name: 'Blocked commits', level: 1 })).toBeVisible()
  const developers = page.getByRole('list', { name: 'Blocked commits in Developers by week' })
  await expect(developers.getByRole('listitem').first()).toContainText('Week of')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'code-quality-report', project)
})
