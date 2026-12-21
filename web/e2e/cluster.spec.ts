import type { Page } from '@playwright/test'
import { expect, overflow, scan, settled, signInAs, test } from './helpers'

const shot = async (page: Page, name: string, project: string) => {
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/${name}-${project}.png`, fullPage: true })
}

test('an admin sees the cluster’s nodes and labels one', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.goto('/admin/cluster')
  await expect(page.getByRole('heading', { name: 'Cluster', level: 1 })).toBeVisible()
  const nodes = page.getByRole('list', { name: 'Nodes' }).getByRole('listitem')
  const second = nodes.filter({ hasText: 'pve-mock-2' })
  await expect(nodes.filter({ hasText: /^pve-mock(?!-2)/ })).toContainText('Active')
  await expect(second).toContainText('Labels: gpu, fast-disk')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'cluster', project)

  await second.getByRole('button', { name: 'Edit labels' }).click()
  const dialog = page.getByRole('dialog', { name: 'Labels of pve-mock-2' })
  const labels = dialog.getByRole('textbox', { name: 'Labels' })
  await labels.fill('gpu fast_disk')
  await expect(dialog).toContainText('“fast_disk” is not a label')
  await expect(dialog.getByRole('button', { name: 'Save labels' })).toBeDisabled()
  await labels.fill('gpu, fast-disk, windows')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  await shot(page, 'cluster-labels', project)
  await dialog.getByRole('button', { name: 'Cancel' }).click()

  // Draining needs a reason. It is not sent: other tests' igloos may sit on this node.
  await second.getByRole('button', { name: 'Drain' }).click()
  const drain = page.getByRole('dialog', { name: 'Drain pve-mock-2' })
  const confirm = drain.getByRole('button', { name: 'Drain the node' })
  await expect(confirm).toBeDisabled()
  await drain.getByRole('textbox', { name: 'Reason' }).fill('Kernel update')
  await expect(confirm).toBeEnabled()
  await expect(drain.getByRole('checkbox', { name: 'Move running igloos now' })).not.toBeChecked()
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  await shot(page, 'cluster-drain', project)
  await drain.getByRole('button', { name: 'Cancel' }).click()
  if (project !== 'desktop') return // both projects run at once: one of them changes the shared mock
  await second.getByRole('button', { name: 'Edit labels' }).click()
  await labels.fill('gpu, fast-disk, windows')
  await dialog.getByRole('button', { name: 'Save labels' }).click()
  await expect(page.getByText('pve-mock-2’s labels are saved.')).toBeVisible()
  await expect(second).toContainText('Labels: gpu, fast-disk, windows')

  // Put the mock back as it was for the next run.
  await second.getByRole('button', { name: 'Edit labels' }).click()
  await dialog.getByRole('textbox', { name: 'Labels' }).fill('gpu, fast-disk')
  await dialog.getByRole('button', { name: 'Save labels' }).click()
  await expect(second).toContainText(/Labels: gpu, fast-disk(?!,)/)
})
