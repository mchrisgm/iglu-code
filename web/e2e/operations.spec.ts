import { expect, overflow, scan, settled, signInAs, test } from './helpers'

// A freeze on a group nobody in the other tests belongs to, so their igloos still start.
test('an admin freezes a group, everyone sees the banner, and the admin lifts it', async ({ page }, testInfo) => {
  const message = `Contractor images are being rebuilt (${testInfo.project.name} ${Date.now()})`
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.goto('/admin/operations')
  await expect(page.getByRole('heading', { name: 'Operations', level: 1 })).toBeVisible()

  const form = page.getByRole('form', { name: 'Freeze' })
  await form.getByLabel('Scope').selectOption('groups')
  await form.getByRole('checkbox', { name: 'Contractors' }).check()
  await form.getByLabel('Message').fill(message)
  await form.getByLabel('Reason').fill('Rebuilding the contractor template')
  await form.getByRole('button', { name: 'Freeze' }).click()
  const row = page.getByRole('list', { name: 'Freezes' }).getByRole('listitem').filter({ hasText: message })
  await expect(row).toContainText('In force')
  await expect(row).toContainText('Contractors')

  // The banner shows on every page once it is asked again.
  await page.goto('/')
  await expect(page.getByRole('status').filter({ hasText: message })).toContainText('Some groups can’t create, start or resume igloos.')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)

  await page.goto('/admin/operations')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/operations-freeze-${testInfo.project.name}.png`, fullPage: true })

  await page.getByRole('button', { name: `Lift the freeze “${message}”` }).click()
  await expect(page.getByRole('list', { name: 'Freezes' }).getByRole('listitem').filter({ hasText: message })).toHaveCount(0)
})

test('someone without ops.freeze is told why', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Dave Diaz')
  await page.goto('/admin/operations')
  await expect(page.getByText('You don’t have access to operations')).toBeVisible()
})
