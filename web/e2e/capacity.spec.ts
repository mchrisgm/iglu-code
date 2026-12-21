import type { Page } from '@playwright/test'
import { expect, overflow, scan, settled, signInAs, test } from './helpers'

const shot = async (page: Page, name: string, project: string) => {
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/${name}-${project}.png`, fullPage: true })
}

test('an admin sees what the cluster has committed, its trend and the queue', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.goto('/admin/capacity')
  await expect(page.getByRole('heading', { name: 'Capacity', level: 1 })).toBeVisible()
  await expect(page.getByRole('heading', { name: 'Committed now' })).toBeVisible()
  await expect(page.getByText(/cores committed/)).toBeVisible()
  await expect(page.getByRole('heading', { name: 'Queue' })).toBeVisible()
  await expect(page.getByRole('heading', { name: 'Biggest users now' })).toBeVisible()
  await expect(page.getByRole('heading', { name: 'Idle for over an hour' })).toBeVisible()
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'capacity', project)

  await page.getByRole('combobox', { name: 'Range' }).selectOption('7d')
  await expect(page.getByRole('combobox', { name: 'Range' })).toHaveValue('7d')
  await expect(page.getByRole('heading', { name: 'Trend' })).toBeVisible()
})
