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
  await expect(page.getByRole('region', { name: 'Containers and virtual machines without an igloo' })).toContainText('None found')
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

test('an admin recovers a failed node’s igloos only once it is confirmed off', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  const seen = new Date(Date.now() - 7 * 60_000).toISOString()
  // The mock's nodes never fail, so a third, offline one is added to what the server says.
  await page.route('**/api/admin/cluster', async (route) => {
    let real
    try {
      real = await (await route.fetch()).json()
    } catch {
      return // the page reloaded before the answer came; the next load is routed again
    }
    real.nodes.push({ ...real.nodes[0], name: 'pve-mock-3', state: 'offline', last_seen: seen, igloos: 2, running: 1, to_move: 2, labels: [], recovering: false })
    await route.fulfill({ json: real })
  })
  await page.route('**/api/admin/cluster/nodes/pve-mock-3/igloos', (route) =>
    route.fulfill({
      json: {
        igloos: [
          { id: '3e0c1a52-0000-4000-8000-0000000000a1', name: 'pricing-model', owner_name: 'Sam Singh', status: 'running' },
          { id: '3e0c1a52-0000-4000-8000-0000000000a2', name: 'old-report', owner_name: 'Fiona Fox', status: 'saved' },
        ],
      },
    }),
  )
  let sent: unknown
  await page.route('**/api/admin/cluster/nodes/pve-mock-3/recover', async (route) => {
    sent = route.request().postDataJSON()
    await route.fulfill({ json: { name: 'pve-mock-3', state: 'offline', recovering: true } })
  })
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.goto('/admin/cluster')
  const failed = page.getByRole('list', { name: 'Nodes' }).getByRole('listitem').filter({ hasText: 'pve-mock-3' })
  await expect(failed).toContainText('Offline')
  await expect(failed).toContainText('2 igloos unavailable until the node is back or they are recovered.')
  await failed.getByRole('button', { name: 'Recover igloos' }).click()
  const dialog = page.getByRole('dialog', { name: 'Recover igloos from pve-mock-3' })
  await expect(dialog.getByRole('list', { name: 'Igloos on pve-mock-3' })).toContainText('pricing-model')
  const all = dialog.getByRole('button', { name: 'Recover all' })
  await dialog.getByRole('textbox', { name: 'Reason' }).fill('Power supply failed')
  await expect(all).toBeDisabled()
  await dialog.getByRole('checkbox', { name: 'pve-mock-3 is powered off' }).check()
  await expect(all).toBeEnabled()
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  await shot(page, 'cluster-recover', project)
  await all.click()
  await expect(page.getByText('pve-mock-3’s igloos are being recovered on other nodes.')).toBeVisible()
  expect(sent).toEqual({ powered_off: true, reason: 'Power supply failed' })
})
