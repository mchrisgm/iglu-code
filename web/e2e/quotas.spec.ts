import type { Page } from '@playwright/test'
import { expect, overflow, scan, settled, signInAs, test } from './helpers'

const shot = async (page: Page, name: string, project: string) => {
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/${name}-${project}.png`, fullPage: true })
}

test('an admin sees a team’s pooled quotas, their use and its running igloos', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  await signInAs(page, 'Microsoft', 'Carol Clark')
  // Mock mode gives Technology 40 cores and Developers 16 (spec §30).
  await page.goto('/admin/settings/igloos_resources')
  const team = page.getByRole('list', { name: 'Team quotas' })
  await expect(team.getByRole('link', { name: 'Developers' })).toBeVisible()
  await expect(team.getByRole('listitem').filter({ hasText: 'Technology' })).toContainText('40 cores')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)

  await team.getByRole('link', { name: 'Developers' }).click()
  await expect(page.getByRole('heading', { name: 'Developers', level: 1 })).toBeVisible()
  await expect(page.getByRole('link', { name: 'Quotas', exact: true })).toHaveAttribute('aria-current', 'page')
  await expect(page.getByRole('meter', { name: 'Running cores' })).toHaveAttribute('aria-valuemax', '16')
  await expect(page.getByRole('heading', { name: 'Last 30 days' })).toBeVisible()
  await expect(page.getByRole('heading', { name: 'Running igloos' })).toBeVisible()
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'group-quotas', project)

  await page.getByRole('button', { name: 'Change quotas' }).click()
  const dialog = page.getByRole('dialog', { name: 'Quotas for Developers' })
  await expect(dialog.getByRole('textbox', { name: 'Running cores (cores)' })).toHaveValue('16')
  await dialog.getByRole('textbox', { name: 'GPUs (GPUs)' }).fill('two')
  await expect(dialog.getByText('A whole number from 0 to 1,000,000, or empty')).toBeVisible()
  await expect(dialog.getByRole('button', { name: 'Save' })).toBeDisabled()
  // The dialog fades in; scanning mid-fade reads blended colours as low contrast.
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  await shot(page, 'group-quotas-edit', project)
  await dialog.getByRole('button', { name: 'Cancel' }).click()

  await page.getByRole('link', { name: 'Changes to these quotas' }).click()
  // Mock mode seeds the quotas directly, so they have no versions until the first change.
  await expect(page.getByRole('heading', { name: 'History of this group’s quotas', level: 1 })).toBeVisible()
})
