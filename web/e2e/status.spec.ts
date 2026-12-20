import { expect, overflow, scan, settled, test } from './helpers'

test('the status page shows each component to anyone on the LAN', async ({ page }, testInfo) => {
  await page.goto('/status')
  await expect(page.getByRole('heading', { name: 'Iglu status', level: 1 })).toBeVisible()
  await expect(page.getByRole('status')).toContainText('Iglu is working normally.')
  const components = page.getByRole('list', { name: 'Components' })
  for (const name of ['Sign-in', 'Workspaces', 'Hosting', 'Data access', 'Git access', 'Package downloads', 'Egress', 'Backups', 'Compute node 1']) {
    await expect(components.getByRole('listitem').filter({ hasText: name })).toContainText('Working')
  }
  // Never a host name, an igloo or an address.
  await expect(page.locator('body')).not.toContainText(/pve|\d+\.\d+\.\d+\.\d+/)

  const json = await (await page.request.get('/status.json')).json()
  expect(json.status).toBe('operational')
  expect(json.components.map((c: { id: string }) => c.id)).toContain('node-1')

  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/status-page-${testInfo.project.name}.png`, fullPage: true })
})
