import type { Page } from '@playwright/test'
import { expect, overflow, scan, settled, signInAs, test } from './helpers'

const shot = async (page: Page, name: string, project: string) => {
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/${name}-${project}.png`, fullPage: true })
}

// The mock seeds Base 2026.12.1 (current) and 2026.11.1 (deprecated by its scan).
const versionRow = (page: Page, version: string) => page.getByRole('list', { name: 'Versions of Base' }).getByRole('listitem').filter({ hasText: version })

test('a policy admin reads template scans and blocks an old version', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  await signInAs(page, 'Microsoft', 'Frank Foster')
  await page.getByRole('link', { name: 'Admin', exact: true }).click()
  await page.getByRole('navigation', { name: 'Admin' }).getByRole('link', { name: 'Templates', exact: true }).click()
  await expect(page.getByRole('heading', { name: 'Templates', level: 1 })).toBeVisible()

  const current = versionRow(page, '2026.12.1')
  await expect(current).toContainText('Current')
  await expect(current).toContainText('1 high, 3 medium (1 fixable), 12 low (2 fixable)')
  const old = versionRow(page, '2026.11.1')
  await expect(old).toContainText('2 critical (2 fixable)')
  await old.getByText('Worst 3 findings').click()
  await expect(old.getByRole('list', { name: 'Worst findings in Base 2026.11.1' })).toContainText('CVE-2026-40001 critical libssl-mock 3.0.11-1, fixed in 3.0.15-1')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'templates', project)

  // One project changes the shared mock template, so the two never race.
  if (project !== 'desktop') return
  // An earlier run that stopped half way may have left it blocked.
  if ((await old.textContent())?.includes('Blocked since')) {
    await old.getByRole('button', { name: 'Deprecate Base 2026.11.1' }).click()
    await page.getByRole('dialog').getByRole('button', { name: 'Deprecate' }).click()
  }
  await expect(old).toContainText('Deprecated')
  await old.getByRole('button', { name: 'Block Base 2026.11.1' }).click()
  const dialog = page.getByRole('dialog', { name: 'Block Base 2026.11.1?' })
  await expect(dialog).toContainText('No new igloos can be made from it.')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  await shot(page, 'template-block', project)
  await dialog.getByRole('button', { name: 'Block' }).click()
  await expect(dialog).toBeHidden()
  await expect(old).toContainText('Blocked since')

  await old.getByRole('button', { name: 'Deprecate Base 2026.11.1' }).click()
  await page.getByRole('dialog', { name: 'Deprecate Base 2026.11.1?' }).getByRole('button', { name: 'Deprecate' }).click()
  await expect(old).toContainText('Deprecated')
  await expect(old).not.toContainText('Blocked since')
})

test('an auditor reads templates but cannot change them', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Erin Evans')
  await page.goto('/admin/templates')
  await expect(versionRow(page, '2026.12.1')).toContainText('Current')
  await expect(page.getByRole('button', { name: /^(Block|Deprecate|Make current) / })).toHaveCount(0)
})
