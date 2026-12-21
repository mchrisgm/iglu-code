import { expect, overflow, scan, settled, signInAs, test } from './helpers'

test('an auditor searches the audit log, checks the chain and exports it', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  await signInAs(page, 'Microsoft', 'Erin Evans') // auditor: audit.read and audit.export
  await page.goto('/admin/audit')
  await expect(page.getByRole('heading', { name: 'Audit log', level: 1 })).toBeVisible()
  const events = page.getByRole('list', { name: 'Audit events' })
  // Her own sign-in is there, newest first.
  await expect(events.getByRole('listitem').first()).toBeVisible()

  await page.getByRole('textbox', { name: 'Action' }).fill('auth.login')
  await page.getByRole('combobox', { name: 'Outcome' }).selectOption({ label: 'Succeeded' })
  await page.getByRole('search', { name: 'Filter the audit log' }).getByRole('button', { name: 'Search' }).click()
  await expect(page).toHaveURL(/action=auth\.login/)
  const first = events.getByRole('listitem').first()
  await expect(first).toContainText('auth.login')
  await expect(first).toContainText('Succeeded')
  await first.getByText(/^More about event/).click()
  await expect(first.getByRole('definition').first()).toBeVisible()

  await page.getByRole('button', { name: 'Check the chain' }).click()
  await expect(page.getByRole('status').filter({ hasText: 'The chain is intact' })).toBeVisible()

  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/audit-${project}.png` })

  const download = page.waitForEvent('download')
  await page.getByRole('link', { name: 'Export CSV' }).click()
  expect((await download).suggestedFilename()).toMatch(/\.csv$/)

  // A filter that matches nothing says so and offers a way back.
  await page.getByRole('textbox', { name: 'Action' }).fill('nothing.matches.this')
  await page.getByRole('search', { name: 'Filter the audit log' }).getByRole('button', { name: 'Search' }).click()
  await expect(page.getByText('No events match these filters')).toBeVisible()
  await page.getByRole('button', { name: 'Clear filters' }).first().click()
  await expect(events).toBeVisible()
})

test('an admin cannot read the audit log', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Carol Clark') // admin: no audit.read, by separation of duties
  await page.goto('/admin/roles')
  await expect(page.getByRole('link', { name: 'Audit log' })).toHaveCount(0)
  await page.goto('/admin/audit')
  await expect(page.getByText('You don’t have access to the audit log')).toBeVisible()
})
