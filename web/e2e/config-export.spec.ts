import { expect, signInAs, test } from './helpers'

test('an auditor downloads a signed configuration bundle', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Erin Evans')
  await expect(page.getByRole('button', { name: 'Sign out' })).toBeVisible()
  const bundle = await page.request.get('/api/admin/config/export?settings=all&kinds=policies')
  expect(bundle.status()).toBe(200)
  expect(bundle.headers()['content-type']).toBe('application/zip')
  const body = await bundle.body()
  expect(body.subarray(0, 2).toString()).toBe('PK') // a zip file
  expect(body.includes('manifest.sig')).toBe(true)

  await signInAs(page, 'Microsoft', 'Dave Diaz')
  expect((await page.request.get('/api/admin/config/export?settings=all')).status()).toBe(403)
})
