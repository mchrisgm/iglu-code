import type { Page } from '@playwright/test'
import { expect, overflow, scan, settled, signInAs, test } from './helpers'

const shot = async (page: Page, name: string, project: string) => {
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/${name}-${project}.png`, fullPage: true })
}

test('compliance sees the barrier, its members, the register and stopped attempts', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  await signInAs(page, 'Microsoft', 'Quinn Quist')
  await page.getByRole('link', { name: 'Admin', exact: true }).click()
  await page.getByRole('link', { name: 'Barriers & crossings' }).click()
  await expect(page.getByRole('heading', { name: 'Barriers & crossings', level: 1 })).toBeVisible()
  await expect(page.getByRole('list', { name: 'Barriers' }).getByRole('link', { name: 'Research and Trading' })).toBeVisible()
  const register = page.getByRole('list', { name: 'Crossings' })
  await expect(register.getByRole('listitem').filter({ hasText: 'Bob Brown with Pete Park' })).toContainText('Crossing in force')
  await expect(page.getByRole('link', { name: 'Download register (CSV)' })).toHaveAttribute('href', '/api/admin/barrier-crossings/export')
  await expect(page.getByRole('heading', { name: 'Stopped attempts, last 30 days' })).toBeVisible()
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'barriers', project)

  await page.getByRole('link', { name: 'Research and Trading' }).click()
  await expect(page.getByRole('heading', { name: 'Research and Trading', level: 1 })).toBeVisible()
  await expect(page.getByRole('heading', { name: 'Members per side' })).toBeVisible()
  await expect(page.getByRole('heading', { name: /^Side A: Research/ })).toBeVisible()
  await expect(page.getByRole('heading', { name: 'Cut off by this barrier' })).toBeVisible()
  await expect(page.getByRole('heading', { name: 'Crossings of this barrier' })).toBeVisible()
  await expect(page.getByRole('link', { name: 'History' })).toBeVisible()
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'barrier', project)
})

test('compliance makes a barrier that blocks outright', async ({ page }, testInfo) => {
  const name = `Deal team ${testInfo.project.name}`
  await signInAs(page, 'Microsoft', 'Quinn Quist')
  await page.goto('/admin/barriers')
  const list = page.getByRole('list', { name: 'Barriers' })
  await expect(list).toBeVisible()
  // Barriers are switched off, never deleted: a rerun finds the one an earlier run made.
  if (!(await list.getByRole('link', { name, exact: true }).isVisible())) {
    await page.getByRole('link', { name: 'New barrier' }).click()
    await page.getByRole('button', { name: 'Create barrier' }).click()
    await expect(page.getByText('Give the barrier a name.')).toBeVisible()
    await page.getByRole('textbox', { name: 'Name' }).fill(name)
    await page.getByRole('combobox', { name: 'Mode' }).selectOption({ label: 'Blocked outright' })
    await page.getByRole('group', { name: 'Side A' }).getByRole('checkbox', { name: 'Developers' }).check()
    await page.getByRole('group', { name: 'Side B' }).getByRole('checkbox', { name: 'Developers' }).check()
    await page.getByRole('button', { name: 'Create barrier' }).click()
    await expect(page.getByText('A group can be on one side only.')).toBeVisible()
    await page.getByRole('group', { name: 'Side B' }).getByRole('checkbox', { name: 'Developers' }).uncheck()
    await page.getByRole('group', { name: 'Side B' }).getByRole('checkbox', { name: 'Contractors' }).check()
    await page.getByRole('button', { name: 'Create barrier' }).click()
  } else {
    await list.getByRole('link', { name, exact: true }).click()
  }
  await expect(page.getByRole('heading', { name, level: 1 })).toBeVisible()
  await expect(page.getByText('Blocked outright')).toBeVisible()
})

test('a person sees their wall crossing and asks for another', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Bob Brown')
  await page.goto('/profile')
  const mine = page.getByRole('list', { name: 'Your crossings' })
  await expect(mine.getByRole('listitem').filter({ hasText: 'Bob Brown with Pete Park' })).toContainText('Crossing in force')
  await page.getByRole('button', { name: 'Ask for a wall crossing' }).click()
  const dialog = page.getByRole('dialog', { name: 'Ask for a wall crossing' })
  await dialog.getByRole('button', { name: 'Send request' }).click()
  await expect(dialog.getByText('Give an email address, a sign-in name or a link.')).toBeVisible()
  await dialog.getByRole('textbox', { name: 'Who or what you need' }).fill('nobody@firm.example')
  await dialog.getByRole('textbox', { name: 'Why' }).fill('Joint review of the published model.')
  await dialog.getByRole('button', { name: 'Send request' }).click()
  await expect(dialog.getByRole('alert')).toBeVisible()
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
})

test('adding someone across a barrier is refused by name, with no override for a plain admin', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.goto('/admin/groups')
  await page.getByRole('link', { name: 'Research', exact: true }).click()
  await page.getByRole('button', { name: 'Add people' }).click()
  const dialog = page.getByRole('dialog', { name: 'Add people to Research' })
  await dialog.getByLabel('People').fill('pete@firm.example')
  await dialog.getByRole('button', { name: 'Preview' }).click()
  await dialog.getByRole('button', { name: 'Add 1 person' }).click()
  await expect(dialog.getByRole('alert')).toContainText('"Research and Trading"')
  await expect(dialog.getByLabel('Reason for overriding the barrier')).toHaveCount(0)
})
