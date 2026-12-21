import { expect, scan, signInAs, test } from './helpers'

// Pages load when first opened. A tab left open across a release then asks for
// a page script the server no longer has; the rest of Iglu must stay usable.
test('a page whose script is gone says so, leaves the shell working, and loads after a reload', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Alice Adams')
  await expect(page.getByRole('heading', { name: 'Dashboard', level: 1 })).toBeVisible()

  await page.route('**/assets/Notifications-*.js', (route) => route.fulfill({ status: 404, body: '' }))
  await page.locator('[data-tour="notifications-bell"]').click()
  const failed = page.getByRole('alert').filter({ hasText: 'This page didn’t load' })
  await expect(failed).toBeVisible()
  await expect(failed).toContainText('Iglu may have been updated')
  expect((await scan(page)).violations).toEqual([])

  // The shell is still there, and another page opens.
  await page.getByRole('link', { name: 'Iglu, go to the dashboard' }).click()
  await expect(page.getByRole('heading', { name: 'Dashboard', level: 1 })).toBeVisible()

  // Back on the failed page, Try again reloads and gets the script.
  await page.locator('[data-tour="notifications-bell"]').click()
  await expect(failed).toBeVisible()
  await page.unroute('**/assets/Notifications-*.js')
  await failed.getByRole('button', { name: 'Try again' }).click()
  await expect(page.getByRole('heading', { name: 'Notifications', level: 1 })).toBeVisible()
})
