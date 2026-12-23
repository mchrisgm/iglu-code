import type { Page } from '@playwright/test'
import { expect, overflow, removeIgloo, scan, settled, signInAs, test } from './helpers'

const checked = async (page: Page, name: string, project: string) => {
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBeLessThanOrEqual(0)
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/${name}-${project}.png`, fullPage: true })
}

test('a virtual machine is chosen, saved with its programs running, and resumed', async ({ page }, testInfo) => {
  test.slow()
  const project = testInfo.project.name
  const name = `${project}-kernel`
  // The other screen size may be signing Omar in at this very moment.
  await expect(async () => {
    await signInAs(page, 'Microsoft', 'Omar Osman')
    await expect(page.getByRole('heading', { name: 'Dashboard' })).toBeVisible()
  }).toPass({ timeout: 40_000 })
  await removeIgloo(page, name)
  await page.reload()

  await page.getByRole('button', { name: 'New igloo' }).click()
  const dialog = page.getByRole('dialog', { name: 'New igloo' })
  await dialog.getByRole('radio', { name: 'Blank workspace' }).check()
  await dialog.getByRole('textbox', { name: 'Name' }).fill(name)

  // Omar's policies allow both kinds. Each shows its own templates and sizes.
  const templates = dialog.locator('[data-tour="new-igloo-templates"]')
  const memory = dialog.getByRole('spinbutton', { name: 'Memory per igloo (MB)' })
  const keep = dialog.getByRole('checkbox', { name: 'Save running programs' })
  const share = dialog.getByRole('checkbox', { name: 'Team share' })
  await expect(dialog.getByRole('radio', { name: 'Container', exact: true })).toBeChecked()
  await expect(templates.getByRole('radio', { name: /^Base/ })).toBeChecked()
  await expect(templates).not.toContainText('Linux virtual machine')
  await expect(keep).toHaveCount(0)
  await expect(share).toBeEnabled()
  await expect(memory).toHaveAttribute('max', '16384')

  await dialog.getByRole('radio', { name: 'Linux virtual machine', exact: true }).check()
  await expect(templates.getByRole('radio', { name: /^Linux virtual machine/ })).toBeChecked()
  await expect(memory).toHaveAttribute('max', '32768')
  await expect(keep).toBeChecked()
  await expect(share).toBeDisabled()
  // The machine signs in to a drive itself, so its shared account and
  // administrator rights do not go together.
  await dialog.getByRole('checkbox', { name: 'Build share' }).check()
  await expect(dialog.getByText('It signs in with a shared account, whose password an administrator of a virtual machine could read.')).toBeVisible()
  await dialog.getByRole('button', { name: 'Turn off administrator rights' }).click()
  await expect(dialog.getByText('It signs in with a shared account')).toHaveCount(0)
  await expect(dialog.getByText('A virtual machine cannot use NFS drives, only a container can.')).toBeVisible()

  await dialog.getByRole('spinbutton', { name: 'Cores per igloo' }).fill('2')
  await memory.fill('8192')
  await dialog.getByRole('spinbutton', { name: 'Disk per igloo (GB)' }).fill('40')
  await dialog.getByRole('heading', { name: 'Basics' }).evaluate((e) => e.scrollIntoView({ block: 'nearest' }))
  await checked(page, 'vm-new-igloo', project)
  await dialog.getByRole('button', { name: 'Create igloo' }).click()
  const making = page.getByRole('dialog', { name: `Making ${name}` })
  await expect(making.getByText(`${name} is ready.`)).toBeVisible({ timeout: 40_000 })
  await making.getByRole('button', { name: 'Close', exact: true }).last().click()

  // Finish keeps the programs, and says so before and after.
  const card = page.getByRole('listitem').filter({ has: page.getByRole('heading', { name }) })
  await expect(card).toContainText('Linux virtual machine')

  // The machine connects its drive itself, so it waits for no restart.
  await card.getByRole('link', { name, exact: true }).click()
  const drive = page.getByRole('list', { name: 'Attached data' }).getByRole('listitem').filter({ hasText: 'Build share' })
  await expect(drive).toContainText('/mnt/drives/build-share')
  await expect(drive.getByRole('button', { name: /Restart now/ })).toHaveCount(0)
  await checked(page, 'vm-drive', project)
  await page.goto('/')

  await card.getByRole('button', { name: 'Finish work' }).click()
  const finish = page.getByRole('dialog', { name: `Finish work on ${name}?` })
  await expect(finish).toContainText('Your files, installed tools and running programs are saved.')
  await expect(finish.getByRole('button', { name: 'Save anyway' })).toBeEnabled()
  await checked(page, 'vm-finish', project)
  await finish.getByRole('button', { name: 'Save anyway' }).click()
  await expect(finish).toBeHidden()
  await expect(card).toContainText('Saved with programs running', { timeout: 40_000 })
  await checked(page, 'vm-saved', project)
  await card.getByRole('button', { name: 'Save points' }).click()
  const points = page.getByRole('dialog', { name: `Save points of ${name}` })
  await expect(points.getByRole('list', { name: 'Save points' }).getByRole('listitem').first()).toContainText('Saved with programs running')
  await checked(page, 'vm-save-points', project)
  await points.getByRole('button', { name: 'Close', exact: true }).last().click()

  await card.getByRole('button', { name: 'Resume' }).click()
  await expect(card).toContainText('Running', { timeout: 40_000 })
  await expect(card).not.toContainText('Saved with programs running')
  await removeIgloo(page, name)
})
