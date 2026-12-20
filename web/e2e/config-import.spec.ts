import { expect, overflow, scan, settled, signInAs, test } from './helpers'

test('an admin downloads a bundle and checks it before importing', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await expect(page.getByRole('button', { name: 'Sign out' })).toBeVisible()
  await page.goto('/admin/settings/config_export_import')
  const exporting = page.getByRole('region', { name: 'Export' })
  await expect(exporting.getByRole('checkbox', { name: 'Everything' })).toBeChecked()
  await exporting.getByRole('checkbox', { name: 'Everything' }).uncheck()
  await exporting.getByRole('checkbox', { name: 'Settings' }).uncheck()
  await expect(exporting.getByRole('button', { name: 'Download bundle' })).toBeDisabled()
  await exporting.getByRole('checkbox', { name: 'Policies' }).check()
  await exporting.getByRole('checkbox', { name: 'Roles' }).check()
  const [download] = await Promise.all([page.waitForEvent('download'), exporting.getByRole('button', { name: 'Download bundle' }).click()])
  expect(download.suggestedFilename()).toMatch(/^iglu-config-\d{8}-\d{6}\.zip$/)
  const bundle = await download.path()
  await expect(page.getByRole('region', { name: 'Nightly backups' })).toContainText('Set the nightly backup folder below')

  // Not a bundle: the dry run says so.
  const importing = page.getByRole('region', { name: 'Import' })
  await importing.getByLabel('Bundle', { exact: true }).setInputFiles({ name: 'notes.zip', mimeType: 'application/zip', buffer: Buffer.from('not a zip') })
  await expect(importing.getByRole('alert')).toBeVisible()

  // This Iglu's own bundle: signed by it, and nothing has changed since.
  await importing.getByLabel('Bundle', { exact: true }).setInputFiles(bundle)
  await expect(importing.getByText('Signed by this Iglu')).toBeVisible()
  await expect(importing.getByText('Nothing in this bundle differs from this Iglu.')).toBeVisible()
  await importing.getByRole('checkbox', { name: /^Show the \d+ unchanged$/ }).check()
  await expect(importing.getByRole('list', { name: 'Objects' }).getByRole('listitem').first()).toContainText('Unchanged')
  await importing.getByRole('checkbox', { name: /^Show the \d+ unchanged$/ }).uncheck()
  await expect(importing.getByRole('list', { name: 'Before you can import' })).toContainText('Nothing is chosen to import.')
  await expect(importing.getByRole('button', { name: 'Propose the import' })).toBeDisabled()
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/config-import-${project}.png`, fullPage: true })
})
