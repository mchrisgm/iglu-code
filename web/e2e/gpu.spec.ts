import type { Page } from '@playwright/test'
import { expect, overflow, removeIgloo, scan, settled, signInAs, test } from './helpers'

const checked = async (page: Page, name: string, project: string) => {
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBeLessThanOrEqual(0)
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/${name}-${project}.png`, fullPage: true })
}

test('a person picks a graphics card, and sees how busy it is', async ({ page }, testInfo) => {
  test.setTimeout(150_000)
  const project = testInfo.project.name
  const name = `${project}-training`
  // The other screen size may be signing Lena in at this very moment.
  await expect(async () => {
    await signInAs(page, 'Microsoft', 'Lena Lund')
    await expect(page.getByRole('heading', { name: 'Dashboard' })).toBeVisible()
  }).toPass({ timeout: 40_000 })
  await removeIgloo(page, name)
  await page.reload()

  await page.getByRole('button', { name: 'New igloo' }).click()
  const dialog = page.getByRole('dialog', { name: 'New igloo' })
  await dialog.getByRole('radio', { name: 'Blank workspace' }).check()
  await dialog.getByRole('textbox', { name: 'Name' }).fill(name)
  await dialog.getByRole('spinbutton', { name: 'Cores per igloo' }).fill('2')
  await dialog.getByRole('spinbutton', { name: 'Memory per igloo (MB)' }).fill('4096')
  await dialog.getByRole('spinbutton', { name: 'Disk per igloo (GB)' }).fill('20')

  // A template without the driver's libraries cannot use one, and says which can.
  const gpu = dialog.getByRole('combobox', { name: 'GPU' })
  const field = dialog.locator('[data-tour="new-igloo-gpu"]')
  const summary = dialog.locator('[data-tour="new-igloo-summary"]')
  await expect(gpu).toBeDisabled()
  await expect(field).toContainText('This template cannot use a GPU. For one, pick GPU')
  await dialog.locator('[data-tour="new-igloo-templates"]').getByRole('radio', { name: /^GPU/ }).check()
  await expect(gpu).toBeEnabled()
  await expect(gpu.getByRole('option')).toHaveText(['None', /^A100 80GB PCIe 3g\.40gb, a slice, 39 GB \(\d of 2 free\)$/, /^Tesla T4, shared, 4 GB \(\d of 4 free\)$/])
  const cost = dialog.locator('[data-tour="new-igloo-cost"]')
  const before = await cost.textContent()
  await gpu.selectOption({ label: await gpu.getByRole('option', { name: /^Tesla T4/ }).innerText() })
  await expect(summary).toContainText('Tesla T4, shared')
  await expect(cost).not.toHaveText(before ?? '')
  await gpu.evaluate((e) => e.scrollIntoView({ block: 'center' }))
  await checked(page, 'gpu-new-igloo', project)

  // A virtual machine gets a whole card, so the shared one goes when the kind changes.
  await dialog.getByRole('radio', { name: 'Linux virtual machine', exact: true }).check()
  await expect(gpu).toHaveValue('')
  await expect(gpu.getByRole('option')).toHaveText(['None', /^Tesla V100 PCIe 32GB, whole card.* \(\d of 1 free\)$/])
  await dialog.getByRole('radio', { name: 'Container', exact: true }).check()
  await dialog.locator('[data-tour="new-igloo-templates"]').getByRole('radio', { name: /^GPU/ }).check()
  await gpu.selectOption({ label: await gpu.getByRole('option', { name: /^Tesla T4/ }).innerText() })
  await dialog.getByRole('button', { name: 'Create igloo' }).click()
  const making = page.getByRole('dialog', { name: `Making ${name}` })
  await expect(making.getByText(`${name} is ready.`)).toBeVisible({ timeout: 40_000 })
  await making.getByRole('button', { name: 'Close', exact: true }).last().click()

  const card = page.getByRole('listitem').filter({ has: page.getByRole('heading', { name }) })
  await card.getByRole('link', { name, exact: true }).click()
  await expect(page.getByRole('heading', { name, level: 1 })).toBeVisible()
  // The use of a card is written down once a minute, and the page looks once a minute too.
  await expect(async () => {
    await page.reload()
    await expect(page.getByRole('heading', { name: 'GPU', exact: true })).toBeVisible({ timeout: 4000 })
  }).toPass({ timeout: 80_000, intervals: [5000] })
  await checked(page, 'gpu-igloo-page', project)
  await removeIgloo(page, name)
})

test('an admin sees the cards and chooses what one is for', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  // One unused card for each screen size: both change the mock cluster at once.
  const address = project === 'desktop' ? '0000:86:00.0' : '0000:af:00.0'
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.goto('/admin/cluster')
  const cards = page.getByRole('list', { name: 'GPUs', exact: true }).getByRole('listitem')
  await expect(cards).toHaveCount(5)
  await expect(cards.filter({ hasText: 'Tesla T4' })).toContainText('Shared by containers')
  await expect(cards.filter({ hasText: 'A100 80GB PCIe' })).toContainText('Split into slices of 3g.40gb')
  await expect(cards.filter({ hasText: 'Tesla V100' })).toContainText('Whole, for virtual machines')
  const mine = cards.filter({ hasText: address })
  await expect(mine).toContainText('Not used')
  await page.locator('[data-tour="cluster-gpus"]').scrollIntoViewIfNeeded()
  await checked(page, 'gpu-cluster', project)

  await mine.getByRole('button', { name: `Change the use of L4 at ${address}` }).click()
  const dialog = page.getByRole('dialog', { name: 'Use of L4' })
  const use = dialog.getByRole('combobox', { name: 'Use' })
  await expect(use.getByRole('option')).toHaveText(['Not used', 'Shared by containers', 'Whole, for virtual machines']) // an L4 cannot be split
  await use.selectOption('Shared by containers')
  await expect(dialog).toContainText('They share its memory')
  await checked(page, 'gpu-use', project)
  await dialog.getByRole('button', { name: 'Save use' }).click()
  await expect(page.getByText('The use of L4 is saved.')).toBeVisible()
  await expect(mine).toContainText('0 of 4 places in use')

  // Put the mock back as it was for the next run.
  await mine.getByRole('button', { name: `Change the use of L4 at ${address}` }).click()
  await use.selectOption('Not used')
  await dialog.getByRole('button', { name: 'Save use' }).click()
  await expect(mine).toContainText('Not used')
})
