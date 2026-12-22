import { expect, overflow, scan, settled, signInAs, test } from './helpers'

test('System status shows the checks, the background workers and the versions', async ({ page }, testInfo) => {
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.goto('/admin/roles')
  await page.getByRole('navigation', { name: 'Admin' }).getByRole('link', { name: 'System status' }).click()
  await expect(page.getByRole('heading', { name: 'System status', level: 1 })).toBeVisible()

  const checks = page.getByRole('list', { name: 'Checks' })
  for (const name of ['Database', 'Database schema up to date', 'Proxmox', 'Background workers']) {
    await expect(checks.getByRole('listitem').filter({ hasText: name }).first()).toContainText('Working')
  }
  const workers = page.getByRole('list', { name: 'Background workers' })
  for (const name of ['Igloo reconcile loop', 'Igloo builds', 'Entitlement change listener', 'Timed notices']) {
    await expect(workers.getByRole('listitem').filter({ hasText: name })).toContainText('Alive')
  }
  await expect(page.locator('[data-tour="system-versions"]')).toContainText('base 2026.12.1')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  if (process.env.IGLU_SCREENSHOTS === '1') {
    await page.screenshot({ path: `../docs/screenshots/system-status-${testInfo.project.name}.png`, fullPage: true })
  }

  // A failing check is named with its cause; played back, as the real ones work here.
  await page.route('**/api/admin/system-status', async (route) => {
    const real = await (await route.fetch()).json()
    real.checks = real.checks.map((c: { name: string }) => (c.name === 'proxmox' ? { ...c, ok: false, error: 'proxmox: GET /nodes: connection refused' } : c))
    await route.fulfill({ json: real })
  })
  await page.reload()
  await expect(checks.getByRole('listitem').filter({ hasText: 'Proxmox' })).toContainText('Failing')
  await expect(checks).toContainText('connection refused')
})

test('an admin reads the API reference; someone who is no admin does not', async ({ page }, testInfo) => {
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.goto('/admin/system')
  await page.getByRole('link', { name: 'API reference' }).click()
  await expect(page).toHaveURL(/\/api\/docs$/)
  await expect(page.getByRole('heading', { level: 1 })).toBeVisible()
  const one = page.locator('#op-listProjects')
  await one.locator('summary').click()
  await expect(one).toContainText('Responses')
  expect((await scan(page, 'header', '#op-listProjects', '#schema-Error')).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  if (process.env.IGLU_SCREENSHOTS === '1') {
    await page.screenshot({ path: `../docs/screenshots/api-docs-${testInfo.project.name}.png` })
  }
  await signInAs(page, 'Microsoft', 'Alice Adams')
  expect((await page.request.get('/api/docs')).status()).toBe(403)
})
