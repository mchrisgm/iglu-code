import type { Page } from '@playwright/test'
import { expect, overflow, scan, settled, signInAs, test } from './helpers'

const shot = async (page: Page, name: string, project: string, fullPage = true) => {
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/${name}-${project}.png`, fullPage })
}

test('a command auditor reads what someone typed, after saying why', async ({ page }, testInfo) => {
  await signInAs(page, 'Microsoft', 'Gina Gray')
  await page.getByRole('link', { name: 'Admin', exact: true }).click()
  await page.getByRole('link', { name: 'Command audit' }).click()
  await expect(page.getByRole('heading', { name: 'Command audit', level: 1 })).toBeVisible()

  const form = page.locator('[data-tour="command-audit-form"]')
  await form.locator('[data-tour="command-audit-read"]').click()
  await expect(form).toContainText('Choose a person, an igloo or both')
  await expect(form).toContainText('Say why in 10 to 500 characters')

  await form.getByLabel('Find a person').fill('Hugo')
  await form.getByRole('combobox', { name: 'Person' }).selectOption('Hugo Hale')
  await form.getByLabel('Find an igloo').fill('vendor')
  await form.getByRole('combobox', { name: 'Igloo' }).selectOption('vendor-portal (Hugo Hale)')
  await form.getByLabel('Reason').fill('Case 42: unusual traffic')
  await form.locator('[data-tour="command-audit-read"]').click()

  const list = page.getByRole('list', { name: 'Commands' })
  await expect(list.getByRole('listitem')).toHaveCount(21)
  await expect(list.getByRole('listitem').first()).toContainText("git commit -am 'Fix the invoice total'")
  await expect(list).toContainText('PGPASSWORD=[masked] psql')
  await expect(list).not.toContainText('demo-only')

  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'command-audit', testInfo.project.name)
})

test('an admin cannot read recorded commands', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.goto('/admin/command-audit')
  await expect(page.getByRole('heading', { name: 'You don’t have access to recorded commands' })).toBeVisible()
  await expect(page.getByRole('link', { name: 'Command audit' })).toHaveCount(0)
  expect((await page.request.get('/api/admin/command-audit/requests')).status()).toBe(403)
})

test('making an igloo says that its commands will be recorded, and which policy asks for it', async ({ page }, testInfo) => {
  await signInAs(page, 'GitHub', 'Hugo Hale')
  await page.getByRole('button', { name: 'New igloo' }).first().click()
  const notice = page.getByRole('dialog', { name: 'New igloo' }).locator('[data-tour="new-igloo-recorded"]')
  await expect(notice).toContainText('Commands typed in this igloo’s terminals are recorded')
  await expect(notice).toContainText('for 180 days')
  await expect(notice).toContainText('Required by Contractors, policy Contractor-Basic v1')
  await notice.scrollIntoViewIfNeeded()
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  await shot(page, 'command-audit-notice', testInfo.project.name, false)
})
