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

// A page that reads itself again while something is made must outlive one failed
// request: a server that restarts, or a moment without a network.
test('a refresh that fails leaves the page as it is, and is made up for', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await expect(page.getByRole('heading', { name: 'Dashboard', level: 1 })).toBeVisible()
  const made = { id: '3e0c1a52-0000-4000-8000-0000000000e1', igloo: 'nightly', reason: 'A copy', file: '', node: 'pve-mock', bytes: 0, at: '2026-12-20T10:00:00Z', note: '' }
  let asked = 0
  await page.route('**/api/admin/exports', async (route) => {
    asked++
    if (asked === 2) return route.fulfill({ status: 502, body: 'Bad gateway' })
    await route.fulfill({ json: { storage: 'exports-mock', problem: '', unreachable_nodes: [], exports: [{ ...made, status: asked === 1 ? 'making' : 'ready' }] } })
  })
  await page.goto('/admin/exports')
  const item = page.getByRole('list', { name: 'Exports' }).getByRole('listitem')
  await expect(item).toBeVisible()
  await item.evaluate((el) => (el.dataset.same = 'yes')) // gone if the page is drawn anew
  await expect(item).toContainText('Ready', { timeout: 15_000 })
  await expect(item).toHaveAttribute('data-same', 'yes')
  await expect.poll(() => asked).toBe(3)

  // A refusal still shows, instead of what the person may no longer see.
  await page.unroute('**/api/admin/exports')
  asked = 0
  await page.route('**/api/admin/exports', (route) =>
    ++asked === 1
      ? route.fulfill({ json: { storage: 'exports-mock', problem: '', unreachable_nodes: [], exports: [{ ...made, status: 'making' }] } })
      : route.fulfill({ status: 403, json: { error: 'forbidden', message: 'Denied.' } }),
  )
  await page.reload()
  await expect(item).toBeVisible()
  await expect(item).toHaveCount(0, { timeout: 15_000 })
})
