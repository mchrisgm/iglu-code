import { expect, overflow, scan, settled, signInAs, test } from './helpers'

// Bob (Analysts) makes igloos in no other test, and may run one at a time, so
// one screen size does the work and then checks the narrow layout itself.
test('an analyst attaches the data their policy allows to an igloo, and detaches it', async ({ page }, testInfo) => {
  test.skip(testInfo.project.name !== 'desktop', 'Bob may run one igloo: the desktop run checks 360 px too')
  const name = 'data-desk'
  await signInAs(page, 'Microsoft', 'Bob')
  await expect(page.getByRole('heading', { name: 'Dashboard' })).toBeVisible()
  const made = await page.evaluate(async (name) => {
    const list = async () => ((await (await fetch('/api/igloos')).json()) as { igloos: { id: string; name: string }[] }).igloos
    for (const i of (await list()).filter((i) => i.name === name)) await fetch(`/api/igloos/${i.id}?confirm=${i.name}`, { method: 'DELETE' })
    for (let tries = 0; (await list()).some((i) => i.name === name) && tries < 100; tries++) await new Promise((r) => setTimeout(r, 200))
    const res = await fetch('/api/igloos', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ name, description: 'Data', template_id: 'base', settings: { 'igloos.cores': 2, 'igloos.memory_mb': 4096, 'igloos.disk_gb': 20 } }),
    })
    return `${res.status} ${await res.text()}`
  }, name)
  expect(made).toMatch(/^202/)
  await page.reload()
  await page.getByRole('link', { name, exact: true }).click()
  await expect(page.getByRole('heading', { name, level: 1 })).toBeVisible()

  const data = page.locator('[data-tour="igloo-data"]')
  await expect(data.getByText('No data attached')).toBeVisible()
  // Trades UAT needs no approval; the PROD sources do (the research drive by the firm's PROD guardrail), so they are not offered here.
  const source = data.getByRole('combobox', { name: 'Data source' })
  await expect(source.getByRole('option')).toHaveText(['Trades UAT'])
  await expect(data.getByRole('combobox', { name: 'Access' })).toHaveValue('read')
  await data.getByRole('button', { name: 'Attach' }).click()

  const row = data.getByRole('list', { name: 'Attached data' }).getByRole('listitem')
  await expect(row).toHaveCount(1)
  await expect(row).toContainText('Trades UAT')
  await expect(row).toContainText('UAT')
  await expect(row).toContainText('Attached')
  await expect(row).toContainText('Read · From Analyst-Notebook')
  await expect(data.getByText('Nothing else your policies let you attach without asking.')).toBeVisible()
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: '../docs/screenshots/igloo-data-desktop.png', fullPage: true })
  await page.setViewportSize({ width: 360, height: 800 })
  expect(await overflow(page)).toBe(0)
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: '../docs/screenshots/igloo-data-phone-360.png', fullPage: true })

  await data.getByRole('button', { name: 'Detach Trades UAT' }).click()
  await expect(data.getByText('No data attached')).toBeVisible()
  await expect(source).toBeVisible()
})
