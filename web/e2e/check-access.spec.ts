import { expect, overflow, scan, settled, signInAs, test } from './helpers'

test('an admin asks whether someone can do something and reads why', async ({ page }, testInfo) => {
  // Jane (helpdesk) and Dave (no role) sign in once, so Iglu knows them.
  for (const person of ['Jane Jones', 'Dave Diaz']) {
    await signInAs(page, 'Microsoft', person)
    await page.getByRole('button', { name: 'Sign out', exact: true }).click()
  }
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.getByRole('link', { name: 'Admin', exact: true }).click()
  await page.getByRole('link', { name: 'Check access', exact: true }).click()
  await expect(page).toHaveURL(/\/admin\/check-access$/)
  const answer = page.locator('[data-tour="check-access-answer"]')
  const check = page.getByRole('button', { name: 'Check access' })

  // Asking with nothing filled in says what is missing.
  await check.click()
  await expect(page.getByText('Search for a person and choose them.')).toBeVisible()
  await expect(page.getByText('Choose a permission.')).toBeVisible()
  await expect(answer).toHaveCount(0)

  await page.getByRole('searchbox', { name: 'Person', exact: true }).fill('jane')
  await page.getByRole('button', { name: 'Choose Jane Jones' }).click()
  // A person alone is not a question yet: nothing is sent.
  await check.click()
  await expect(page.getByText('Choose a permission.')).toBeVisible()
  await expect(page.getByRole('alert')).toHaveCount(0)
  await page.getByLabel('Permission').selectOption('users.suspend')
  await check.click()
  await expect(answer).toContainText('Allowed: users.suspend via role "helpdesk", assigned to Entra group')
  await expect(answer).toContainText('scope global.')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  if (process.env.IGLU_SCREENSHOTS === '1') {
    await page.screenshot({ path: `../docs/screenshots/check-access-${testInfo.project.name}.png`, fullPage: true })
  }

  // Changing the question clears the old answer until it is asked again.
  await page.getByLabel('Permission').selectOption('roles.manage')
  await expect(answer).toHaveCount(0)
  // The action can be about a particular person.
  await page.getByRole('searchbox', { name: 'Done to' }).fill('dave')
  await page.getByRole('button', { name: 'Choose Dave Diaz' }).click()
  const sent = page.waitForRequest('**/api/admin/check-access')
  await check.click()
  const asked = (await sent).postDataJSON() as { user_id: string; target_user_id?: string }
  expect(asked.target_user_id).toMatch(/^[0-9a-f-]{36}$/)
  expect(asked.target_user_id).not.toBe(asked.user_id)
  await expect(answer).toHaveText('Denied: no role assigned to this person gives roles.manage.')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  if (process.env.IGLU_SCREENSHOTS === '1') {
    await page.screenshot({ path: `../docs/screenshots/check-access-denied-${testInfo.project.name}.png`, fullPage: true })
  }
})

test('Check access says when it is not yours to use, and when the answer could not be fetched', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Dave Diaz') // no role
  await page.goto('/admin/check-access')
  await expect(page.getByText('You don’t have access to Check access')).toBeVisible()
  await page.getByRole('button', { name: 'Sign out', exact: true }).click()

  await signInAs(page, 'Microsoft', 'Erin Evans') // auditor: reads roles
  await page.goto('/admin/check-access')
  await page.getByRole('searchbox', { name: 'Person', exact: true }).fill('erin')
  await page.getByRole('button', { name: 'Choose Erin Evans' }).click()
  await page.getByLabel('Permission').selectOption('roles.read')
  await page.route('**/api/admin/check-access', (route) => route.abort())
  await page.getByRole('button', { name: 'Check access' }).click()
  await expect(page.getByRole('alert')).toHaveText('Unable to check right now. Check your connection and try again.')
  await page.unroute('**/api/admin/check-access')
  await page.getByRole('button', { name: 'Check access' }).click()
  await expect(page.locator('[data-tour="check-access-answer"]')).toContainText('Allowed: roles.read via role "auditor" (inherits "viewer")')
})
