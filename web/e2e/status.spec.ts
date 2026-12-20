import { expect, overflow, scan, settled, signInAs, test } from './helpers'

test('the status page shows each component to anyone on the LAN', async ({ page }, testInfo) => {
  await page.goto('/status')
  await expect(page.getByRole('heading', { name: 'Iglu status', level: 1 })).toBeVisible()
  // Other tests post incidents, so the words vary; each component has one.
  await expect(page.getByRole('status')).toContainText('Iglu')
  const components = page.getByRole('list', { name: 'Components' })
  for (const name of ['Sign-in', 'Workspaces', 'Hosting', 'Data access', 'Git access', 'Package downloads', 'Egress', 'Backups', 'Compute node 1']) {
    await expect(components.getByRole('listitem').filter({ hasText: name }).first()).toContainText(/Working|Degraded|Down|Maintenance/)
  }
  // Never a host name, an igloo or an address.
  await expect(page.locator('body')).not.toContainText(/pve|\d+\.\d+\.\d+\.\d+/)

  const json = await (await page.request.get('/status.json')).json()
  expect(['operational', 'degraded', 'outage', 'maintenance']).toContain(json.status)
  expect(json.components.map((c: { id: string }) => c.id)).toContain('node-1')

  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  if (process.env.IGLU_SCREENSHOTS === '1')
    await page.screenshot({
      path: `../docs/screenshots/status-page-${testInfo.project.name}.png`,
      fullPage: true,
    })
})

test('helpdesk posts an incident, sets a state by hand and resolves it', async ({ page }, testInfo) => {
  const title = `Git pushes fail (${testInfo.project.name} ${Date.now()})`
  // Each screen size sets its own component, as both run at once.
  const component = testInfo.project.name === 'desktop' ? 'Backups' : 'Data access'
  await signInAs(page, 'Microsoft', 'Jane Jones')
  await page.goto('/admin/status')
  await expect(page.getByRole('heading', { name: 'Status page', level: 1 })).toBeVisible()

  const post = page.getByRole('form', {
    name: 'Post an incident or maintenance',
  })
  await post.getByLabel('Title').fill(title)
  await post.getByLabel('What is happening').fill('Pushes to the firm’s Git server **time out**.')
  await post.getByRole('checkbox', { name: 'Git access' }).check()
  await post.getByLabel('Impact').selectOption('outage')
  await post.getByRole('button', { name: 'Post' }).click()
  const row = page.getByRole('list', { name: 'Posts' }).getByRole('listitem').filter({ hasText: title })
  await expect(row).toContainText('Down')

  const set = page.getByRole('form', { name: 'Set a state by hand' })
  await set.getByLabel('Component').selectOption({ label: component })
  await set.getByLabel('Message').fill('Backup storage is being moved')
  await set.getByRole('button', { name: 'Set state' }).click()
  await expect(page.getByRole('list', { name: 'Components' }).getByRole('listitem').filter({ hasText: component })).toContainText('Backup storage is being moved')

  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  if (process.env.IGLU_SCREENSHOTS === '1')
    await page.screenshot({
      path: `../docs/screenshots/status-admin-${testInfo.project.name}.png`,
      fullPage: true,
    })

  await page.goto('/status')
  await expect(page.getByRole('region', { name: 'Happening now' })).toContainText(title)
  await expect(page.getByRole('region', { name: 'Happening now' }).getByRole('article').filter({ hasText: title }).locator('strong')).toHaveText('time out')
  await expect(page.getByRole('list', { name: 'Components' }).getByRole('listitem').filter({ hasText: 'Git access' })).toContainText('Down')
  if (process.env.IGLU_SCREENSHOTS === '1')
    await page.screenshot({
      path: `../docs/screenshots/status-page-incident-${testInfo.project.name}.png`,
      fullPage: true,
    })

  // In the app, the header's dot and a banner point to the page.
  await page.goto('/')
  // The other screen size's incident may be the newer one the banner names.
  await expect(page.getByRole('status').filter({ hasText: 'See the status page' })).toContainText('Git pushes fail')
  await expect(page.getByRole('link', { name: 'Iglu status: Down. Open the status page' })).toBeVisible()
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  if (process.env.IGLU_SCREENSHOTS === '1')
    await page.screenshot({
      path: `../docs/screenshots/status-banner-${testInfo.project.name}.png`,
    })

  await page.goto('/admin/status')
  const form = page.getByRole('form', { name: `Update ${title}` })
  await form.getByLabel('Add an update').fill('Fixed by restarting the Git broker.')
  await form.getByRole('checkbox', { name: 'Resolved' }).check()
  await form.getByRole('button', { name: 'Save' }).click()
  await expect(page.getByRole('list', { name: 'Posts' }).getByRole('listitem').filter({ hasText: title })).toContainText('Resolved')
  await page
    .getByRole('button', {
      name: `Clear the state set by hand for ${component}`,
    })
    .click()
  await expect(page.getByRole('list', { name: 'Components' }).getByRole('listitem').filter({ hasText: component })).not.toContainText('Set by hand')
})
