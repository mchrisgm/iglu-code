import type { Page } from '@playwright/test'
import { expect, igluAdmin, overflow, scan, settled, signInAs, test } from './helpers'

const address = '/admin/settings/encryption_storage'

const shoot = async (page: Page, name: string, project: string) => {
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/${name}-${project}.png`, fullPage: true })
}

const checked = async (page: Page) => {
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
}

// Spec §18: the card, a check of every node, and a report made by hand.
test('an admin sees what is encrypted, checks again and imports a report', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.goto('/admin/roles')
  await page.getByRole('navigation', { name: 'Admin' }).getByRole('link', { name: 'Encryption status' }).click()
  await expect(page).toHaveURL(new RegExp(`${address}$`))

  const card = page.getByRole('region', { name: 'Encryption status' })
  await card.getByRole('button', { name: 'Check now' }).click()
  await expect(card.getByRole('status')).toHaveText(/^Checked\. Last check: /)
  await expect(card.getByText('Encrypted', { exact: true }).first()).toBeVisible()
  await expect(card.getByText('Everything Iglu keeps was found encrypted in the last 7 days.')).toBeVisible()
  const items = card.getByRole('list', { name: 'What should be encrypted' }).getByRole('listitem')
  await expect(items.filter({ hasText: /^Igloo storage local-zfs on pve-mock(?!-)/ })).toContainText('aes-256-gcm')
  await expect(items.filter({ hasText: 'Download staging' })).toContainText('Encrypted')
  await expect(items.filter({ hasText: 'Database connection' })).toContainText('On this machine')
  await checked(page)
  await shoot(page, 'encryption-status', project)

  // A file server without iglu-hostd: somebody ran the script there.
  const node = `files-${project}`
  const report = { version: 1, node, checked_at: new Date().toISOString(), storages: [], paths: [{ path: '/srv/shared', encrypted: false, cipher: '', keys_loaded: false, detail: 'ext4 on /dev/sdb1' }] }
  const said = igluAdmin(['storage', 'import-check'], JSON.stringify(report))
  expect(said).toContain(`Stored the check of ${node}: 0 of 1 encrypted.`)
  await page.reload()
  await expect(items.filter({ hasText: `/srv/shared on ${node}` })).toContainText('Not encrypted')
})

test('the card says what is open, which nodes were silent, and that Iglu will not start', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  const open = {
    required: true,
    encrypted: false,
    checked_at: '2026-12-10T08:00:00Z',
    problems: ['the igloo storage tank was not found encrypted on any node in the last 7 days'],
    items: [
      { kind: 'igloo_storage', name: 'tank', where: 'pve1', state: 'stale', cipher: 'aes-256-gcm', keys_loaded: true, detail: 'rpool/igloos', checked_at: '2026-12-10T08:00:00Z' },
      { kind: 'igloo_storage', name: 'tank', where: 'pve2', state: 'unencrypted', cipher: '', keys_loaded: false, detail: 'LVM volume without LUKS', checked_at: '2026-12-10T08:00:00Z' },
      { kind: 'folder', name: 'Forensic bundles', where: '/srv/forensics', state: 'unchecked', cipher: '', keys_loaded: false, detail: '' },
    ],
    failed: [],
  }
  let broken = true
  await page.route('**/api/admin/storage-encryption', (route) => (broken ? route.fulfill({ status: 500, json: { error: 'internal', message: '' } }) : route.fulfill({ json: open })))
  await page.route('**/api/admin/storage-encryption/check', (route) => route.fulfill({ json: { ...open, failed: [{ node: 'pve2', reason: 'connection refused' }] } }))
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.goto(address)
  await expect(page.getByRole('heading', { name: 'Unable to load the encryption status' })).toBeVisible()
  broken = false
  await page.getByRole('button', { name: 'Try again' }).click()

  const card = page.getByRole('region', { name: 'Encryption status' })
  await expect(card.getByText('Not all encrypted')).toBeVisible()
  await expect(card.getByText('3 of 3 are not known to be encrypted.')).toBeVisible()
  await expect(card.getByRole('alert')).toContainText('Iglu will not start again until this is solved:')
  await card.getByRole('button', { name: 'Check now' }).click()
  await expect(card.getByRole('alert').filter({ hasText: 'These nodes did not answer:' })).toContainText('pve2: connection refused')
  await checked(page)
  await shoot(page, 'encryption-open', project)
})
