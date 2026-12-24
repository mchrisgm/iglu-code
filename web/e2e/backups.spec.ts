import type { Page } from '@playwright/test'
import { expect, freshIgloo, overflow, removeIgloo, scan, settled, signInAs, test } from './helpers'

const checked = async (page: Page, name: string, project: string) => {
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBeLessThanOrEqual(0)
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/${name}-${project}.png`, fullPage: true })
}

test('an admin runs a restore drill and compares the recovery targets', async ({ page }, testInfo) => {
  test.slow()
  const project = testInfo.project.name
  const name = `${project}-backed-up`
  const as = (person: string) =>
    expect(async () => {
      await signInAs(page, 'Microsoft', person)
      await expect(page.getByRole('heading', { name: 'Dashboard' })).toBeVisible()
    }).toPass({ timeout: 40_000 }) // another spec may be signing them in at this very moment
  await as('Ravi Rao')
  await freshIgloo(page, name)
  await as('Carol Clark')

  // The fake cluster backs a new igloo up within seconds.
  const igloos = page.getByRole('list', { name: 'Igloos' })
  await expect(async () => {
    await page.goto('/admin/backups')
    await expect(igloos.getByRole('listitem').filter({ hasText: name })).toContainText('Covered', { timeout: 2000 })
  }).toPass({ timeout: 60_000 })
  await expect(page.getByText(/The backup storage last verified backups/)).toBeVisible()

  // The scheduled drill may be running, and then this one is refused.
  const drills = page.getByRole('list', { name: 'Restore drills' })
  await expect(async () => {
    const run = page.getByRole('button', { name: 'Run a drill now' })
    await expect(run).toBeEnabled({ timeout: 60_000 })
    const [asked] = await Promise.all([page.waitForResponse('**/api/admin/backups/drill', { timeout: 5000 }), run.click({ timeout: 5000 })])
    expect(asked.status()).toBe(204)
  }).toPass({ timeout: 120_000 })
  // Loaded again, the list has this drill first. Until then it may show the
  // other screen size's, which is done and was asked for by Carol too.
  await page.reload()
  await expect(drills.getByRole('listitem').first()).toContainText('Asked for by Carol Clark')
  await expect(drills.getByRole('listitem').first()).toContainText(/(\d) of \1 backups? came back and could be read/, { timeout: 90_000 })
  await expect(drills.getByRole('listitem').first()).toContainText('Passed')
  const targets = page.getByRole('list', { name: 'Recovery targets' })
  await expect(targets.getByRole('listitem').filter({ hasText: 'Recovery time' })).toContainText(/Slowest restore in the last drill: .*Target met/)
  await checked(page, 'backups', project)

  // Targets are whole hours. Saving these again changes nothing for other tests.
  await page.getByRole('button', { name: 'Change targets' }).click()
  const dialog = page.getByRole('dialog', { name: 'Change recovery targets' })
  await dialog.getByRole('textbox', { name: 'Recovery time, in hours' }).fill('0')
  await expect(dialog).toContainText('Enter a whole number of hours from 1 to 8760.')
  await expect(dialog.getByRole('button', { name: 'Save targets' })).toBeDisabled()
  await dialog.getByRole('textbox', { name: 'Recovery time, in hours' }).fill('8')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  await dialog.getByRole('button', { name: 'Save targets' }).click()
  await expect(dialog).toBeHidden()

  // A missed target and a failed drill are marked; played back, as both are met here.
  await page.route('**/api/admin/backups', async (route) => {
    const real = await (await route.fetch()).json()
    real.targets = { ...real.targets, backup_age_seconds: 30 * 3600, rpo_missed: true }
    const [last] = real.drills
    real.drills = [
      { ...last, result: 'failed', samples: [...last.samples.slice(1), { ...last.samples[0], result: 'failed', detail: 'the container started, but its agent did not enrol within 10 minutes' }] },
      ...real.drills.slice(1),
    ]
    await route.fulfill({ json: real })
  })
  await page.reload()
  await expect(targets.getByRole('listitem').filter({ hasText: 'Recovery point' })).toContainText('Target missed')
  await expect(drills.getByRole('listitem').first()).toContainText('its agent did not enrol within 10 minutes')
  await checked(page, 'backups-missed', project)
  await page.unroute('**/api/admin/backups')

  await as('Ravi Rao')
  // An igloo in error can be put back from a backup. It runs here, so its status is played back.
  await page.route('**/api/igloos', async (route) => {
    const real = await (await route.fetch()).json()
    real.igloos = real.igloos.map((i: { name: string }) => (i.name === name ? { ...i, status: 'error', error: 'the backup could not be restored: the storage is not online' } : i))
    await route.fulfill({ json: real })
  })
  await page.goto('/')
  await page.getByRole('listitem').filter({ has: page.getByRole('heading', { name }) }).getByRole('button', { name: 'Backups' }).click()
  const failed = page.getByRole('dialog', { name: `Backups of ${name}` })
  await expect(failed.getByRole('list', { name: 'Save points' })).toBeHidden()
  await failed.getByRole('button', { name: /^Restore Backup .* in place$/ }).first().click()
  await expect(page.getByRole('dialog', { name: 'Restore this backup?' })).toContainText('Every change since the backup is lost.')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  await page.unroute('**/api/igloos')
  await page.goto('/')
  await removeIgloo(page, name)
})
