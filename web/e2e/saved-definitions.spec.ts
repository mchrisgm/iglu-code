import { clientAddress, expect, overflow, scan, settled, signInAs, skipFirstRun, test } from './helpers'

test('a person brings back an igloo file as a saved definition', async ({ page, browser }, testInfo) => {
  const project = testInfo.project.name
  const name = `kept-${project}`
  await signInAs(page, 'Microsoft', 'Pete Park')
  await expect(page.getByRole('button', { name: 'Sign out' })).toBeVisible()
  await page.goto('/profile')
  const field = page.getByLabel('Import an igloo file')
  await field.setInputFiles({ name: 'notes.yaml', mimeType: 'application/yaml', buffer: Buffer.from('colour: blue\n') })
  await expect(page.getByRole('alert').filter({ hasText: 'igloo settings file' })).toBeVisible()
  const file = `version: 1\ntemplate: base\nname: ${name}\ndescription: From another Iglu\nowner: someone@elsewhere.example\nsettings:\n  igloos.cores: 2\n`
  await field.setInputFiles({ name: `${name}.yaml`, mimeType: 'application/yaml', buffer: Buffer.from(file) })
  await expect(page.getByRole('status').filter({ hasText: `Saved ${name} as a definition` })).toBeVisible()

  await page.getByRole('link', { name: 'Provision it from your Dashboard' }).click()
  const list = page.getByRole('list', { name: 'Saved definitions' })
  await expect(list.getByRole('listitem').filter({ hasText: name })).toContainText('Template base')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/saved-definitions-${project}.png`, fullPage: true })

  // An admin with igloos.control can build it for them.
  const theirs = await browser.newContext({
    baseURL: testInfo.project.use.baseURL,
    viewport: testInfo.project.use.viewport,
    extraHTTPHeaders: { 'X-Forwarded-For': clientAddress(`other browser of ${testInfo.testId}`) },
  })
  const admin = await theirs.newPage()
  await skipFirstRun(admin)
  await signInAs(admin, 'Microsoft', 'Carol Clark')
  await expect(admin.getByRole('button', { name: 'Sign out' })).toBeVisible()
  await admin.goto('/admin/users?q=pete')
  await admin.getByRole('button', { name: 'Saved igloos of Pete Park' }).click()
  await expect(admin.getByRole('dialog').getByRole('button', { name: `Build ${name} for Pete Park` })).toBeVisible()
  await settled(admin)
  expect((await scan(admin)).violations).toEqual([])
  expect(await overflow(admin)).toBe(0)
  if (process.env.IGLU_SCREENSHOTS === '1') await admin.screenshot({ path: `../docs/screenshots/saved-igloos-admin-${project}.png` })
  await theirs.close()

  await list.getByRole('button', { name: `Delete the definition ${name}` }).click()
  await expect(page.getByText(name, { exact: true })).toBeHidden() // the other project may keep one of its own a moment longer
})
