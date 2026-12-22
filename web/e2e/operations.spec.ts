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

// A tag no container carries, so the stop reaches no igloo the other tests use.
test('an admin reviews an emergency stop, types its confirmation and follows it to the end', async ({ page }, testInfo) => {
  const tag = `e2e-${testInfo.project.name}-${Date.now()}`.toLowerCase()
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.goto('/admin/operations')
  const form = page.getByRole('form', { name: 'Emergency stop' })
  await form.getByLabel('Scope').selectOption('tag')
  await form.getByLabel('Tag').fill(tag)
  await form.getByLabel('Mode').selectOption('network_cut')
  await expect(form).toContainText('Igloos keep running, for investigation.')
  await form.getByLabel('Reason').fill('Suspicious traffic from the GPU hosts')
  await form.getByRole('button', { name: 'Review the stop' }).click()
  await expect(form).toContainText('This reaches 0 igloos of 0 people')
  const go = form.getByRole('button', { name: 'Cut the network' })
  await expect(go).toBeDisabled()
  await form.getByLabel(`Type ${tag} to confirm`).fill(tag)
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/operations-stop-${testInfo.project.name}.png`, fullPage: true })
  await go.click()

  const row = page.getByRole('list', { name: 'Emergency stops' }).getByRole('listitem').filter({ hasText: `Tag ${tag}` })
  await expect(row).toContainText('Finished')
  await expect(row).toContainText('0 done, 0 remaining')
  await row.getByRole('button', { name: 'Restore network' }).click()
  await row.getByLabel('Reason').fill('All clear')
  await row.getByRole('button', { name: 'Restore network' }).click()
})

test('a freeze sent twice by a double click is made once', async ({ page }) => {
  let made = 0
  await page.route('**/api/admin/freeze', async (route) => {
    if (route.request().method() !== 'POST') return route.fallback()
    made++
    await new Promise((done) => setTimeout(done, 300))
    return route.fulfill({ status: 500, json: { error: 'internal', message: 'Not this time.' } })
  })
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.goto('/admin/operations')
  const form = page.getByRole('form', { name: 'Freeze' })
  await form.getByLabel('Message').fill('Patching')
  await form.getByLabel('Reason').fill('Patching')
  await form.getByRole('button', { name: 'Freeze' }).dblclick()
  await expect(form.getByRole('alert')).toContainText('Not this time.')
  expect(made).toBe(1)
})

test('someone without ops.freeze is told why', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Dave Diaz')
  await page.goto('/admin/operations')
  await expect(page.getByText('You don’t have access to operations')).toBeVisible()
})
