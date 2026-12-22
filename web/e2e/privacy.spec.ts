import { expect, overflow, scan, settled, signInAs, test } from './helpers'

// Runs after the other specs (playwright.config.ts), as Rita, in projects
// privacy-desktop and privacy-phone-360. Nobody is erased: each dialog is cancelled.
const people: Record<string, { person: string; blocked: string; typed: string }> = {
  'privacy-desktop': { person: 'Dave Diaz', blocked: 'Carol Clark', typed: 'Hugo Hale' },
  'privacy-phone-360': { person: 'Nina Nash', blocked: 'Jane Jones', typed: 'Alice Adams' },
}
const shot = (name: string, project: string) => `../docs/screenshots/${project.replace('privacy-', 'privacy-' + name + '-')}.png`

test('My data shows a person what Iglu holds, how long and where, and downloads it', async ({ page }, testInfo) => {
  const { person } = people[testInfo.project.name]
  await signInAs(page, 'Microsoft', person)
  await page.goto('/profile')
  await page.locator('[data-tour="profile-my-data-link"]').click()
  await expect(page.getByRole('heading', { name: 'My data', level: 1 })).toBeVisible()
  const holds = page.locator('[data-tour="my-data-holds"]')
  await expect(holds).toContainText('Your profile')
  await expect(holds).toContainText('Sign-in accounts')
  await expect(page.locator('[data-tour="my-data-retention"]')).toContainText('Keep audit events for2,555 days')
  await expect(page.locator('[data-tour="my-data-locations"]')).toContainText('PostgreSQL on db.firm.example')
  await expect(page.locator('[data-tour="my-data-notice"]')).toHaveAttribute('href', 'https://intranet.firm.example/privacy')

  const download = page.waitForEvent('download')
  await page.locator('[data-tour="my-data-download"]').click()
  expect((await download).suggestedFilename()).toMatch(/\.zip$/)

  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: shot('my-data', testInfo.project.name), fullPage: true })
})

test('Admin Privacy finds a person, exports them and checks an erasure before it runs', async ({ page }, testInfo) => {
  const { person, blocked } = people[testInfo.project.name]
  // Both must have signed in once so Iglu knows them.
  for (const p of [person, blocked]) {
    await signInAs(page, 'Microsoft', p)
    await page.getByRole('button', { name: 'Sign out' }).click()
  }
  await signInAs(page, 'Microsoft', 'Rita Rossi')
  await page.goto('/admin/privacy')
  await expect(page.getByRole('heading', { name: 'Privacy', level: 1 })).toBeVisible()
  await expect(page.locator('[data-tour="privacy-purges"]')).toContainText('platform logs')

  const choose = async (name: string) => {
    await page.locator('[data-tour="privacy-search"]').fill(name)
    const row = page.getByRole('list', { name: 'People found' }).getByRole('listitem').filter({ hasText: name })
    await row.getByRole('button', { name: 'Choose' }).click()
  }

  // Someone who owns a group cannot be erased until the group has another owner.
  await choose(blocked)
  await page.locator('[data-tour="privacy-erase"]').click()
  let dialog = page.getByRole('dialog', { name: `Erase ${blocked}` })
  await expect(dialog.locator('[data-tour="privacy-blockers"]')).toBeVisible()
  await expect(dialog.locator('[data-tour="privacy-erase-submit"]')).toBeDisabled()
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: shot('erase-blocked', testInfo.project.name) })
  await dialog.getByRole('button', { name: 'Cancel' }).click()

  await choose(person)
  const download = page.waitForEvent('download')
  await page.locator('[data-tour="privacy-export"]').click()
  expect((await download).suggestedFilename()).toMatch(/\.zip$/)

  await page.locator('[data-tour="privacy-erase"]').click()
  dialog = page.getByRole('dialog', { name: `Erase ${person}` })
  const submit = dialog.locator('[data-tour="privacy-erase-submit"]')
  await expect(dialog).toContainText('This cannot be undone.')
  await expect(submit).toBeDisabled()
  await dialog.getByLabel('I have checked this request and want to erase this person').check()
  await expect(submit).toBeEnabled()
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: shot('erase', testInfo.project.name) })
  await dialog.getByRole('button', { name: 'Cancel' }).click()
  await expect(dialog).toBeHidden()

  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: shot('admin', testInfo.project.name), fullPage: true })
})

test('recorded commands join an export once a command auditor agrees', async ({ page }, testInfo) => {
  const { typed } = people[testInfo.project.name]
  const reason = `They asked for all of it (${testInfo.project.name})`
  const asRita = async () => {
    await signInAs(page, 'Microsoft', 'Rita Rossi')
    await page.goto('/admin/privacy')
    await page.locator('[data-tour="privacy-search"]').fill(typed)
    await page.getByRole('list', { name: 'People found' }).getByRole('listitem').filter({ hasText: typed }).getByRole('button', { name: 'Choose' }).click()
  }
  await asRita()
  const commands = page.locator('[data-tour="privacy-commands"]')
  await expect(commands).toContainText('unless a command auditor agrees')
  await commands.getByRole('button', { name: 'Ask for commands…' }).click()
  const ask = page.getByRole('dialog', { name: `Ask for the commands of ${typed}` })
  await ask.getByLabel('Reason').fill(reason)
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  await ask.locator('[data-tour="privacy-ask-commands-send"]').click()
  await expect(commands).toContainText('Waiting')
  await page.getByRole('button', { name: 'Sign out' }).click()

  await signInAs(page, 'Microsoft', 'Gina Gray')
  await page.goto('/admin/command-audit')
  const waiting = page.getByRole('list', { name: 'Waiting requests' }).getByRole('listitem').filter({ hasText: reason })
  await expect(waiting).toContainText(`Rita Rossi asks for the commands of ${typed}`)
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: shot('command-request', testInfo.project.name), fullPage: true })
  await waiting.locator('[data-tour="command-audit-agree"]').click()
  await page.getByRole('dialog', { name: `Let Rita Rossi export the commands of ${typed}` }).locator('[data-tour="command-audit-decide"]').click()
  await expect(waiting).toHaveCount(0)
  await page.getByRole('button', { name: 'Sign out' }).click()

  await asRita()
  await expect(commands).toContainText('Agreed')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  const download = page.waitForEvent('download')
  await page.locator('[data-tour="privacy-export"]').click()
  expect((await download).suggestedFilename()).toMatch(/\.zip$/)
  await expect(commands).toContainText('an export has held the commands since')
})
