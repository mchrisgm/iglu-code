import type { Page } from '@playwright/test'
import { clientAddress, expect, freshIgloo, overflow, scan, settled, signInAs, skipFirstRun, test } from './helpers'

const shot = async (page: Page, name: string, project: string, fullPage = true) => {
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/${name}-${project}.png`, fullPage })
}

const checked = async (page: Page) => {
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBeLessThanOrEqual(0)
}

// Ines, Karl and Lola are in no other test; each screen size has an igloo of its own.
test('an owner invites two people into an igloo: one works in it, one watches, and the owner ends it', async ({ page, browser }, testInfo) => {
  test.slow() // three people, and an igloo to build
  const project = testInfo.project.name
  const name = `together-${project === 'desktop' ? 'desk' : 'phone'}`
  const { viewport, baseURL } = testInfo.project.use
  const guest = async (person: string) => {
    const context = await browser.newContext({ viewport, baseURL, extraHTTPHeaders: { 'X-Forwarded-For': clientAddress(`${testInfo.testId} ${person}`) } })
    const theirs = await context.newPage()
    await skipFirstRun(theirs)
    await signInAs(theirs, 'Microsoft', person)
    await expect(theirs.getByRole('heading', { name: 'Dashboard' })).toBeVisible()
    return theirs
  }
  const karl = await guest('Karl Kaya')
  const lola = await guest('Lola Lee')

  await signInAs(page, 'Microsoft', 'Ines Ito')
  await expect(page.getByRole('heading', { name: 'Dashboard' })).toBeVisible()
  const igloo = await freshIgloo(page, name, { 'igloos.cores': 1, 'igloos.memory_mb': 2048, 'igloos.disk_gb': 10 })
  await page.goto(`/igloos/${igloo}`)

  // The owner invites one to work and one to watch.
  const invite = async (person: string, may: string) => {
    await page.getByRole('button', { name: 'Invite to session' }).click()
    const dialog = page.getByRole('dialog', { name: `Invite to a session in ${name}` })
    if (person === 'Karl Kaya') {
      await dialog.getByRole('button', { name: 'Invite', exact: true }).click()
      await expect(dialog.getByText('Choose a person.')).toBeVisible()
    }
    await dialog.getByLabel('Find a person').fill(person.split(' ')[0] ?? '')
    await dialog.getByLabel('Person', { exact: true }).selectOption({ label: person })
    await dialog.getByLabel('They may').selectOption(may)
    if (person === 'Karl Kaya') {
      await checked(page)
      await shot(page, 'collab-invite', project, false)
    }
    await dialog.getByRole('button', { name: 'Invite', exact: true }).click()
    await expect(page.getByText(`Invited ${person}, who has been told.`)).toBeVisible()
  }
  await invite('Karl Kaya', 'pair')
  await invite('Lola Lee', 'watch')
  const people = page.getByRole('list', { name: 'People in this session' })
  await expect(people.getByRole('listitem').filter({ hasText: 'Karl Kaya' })).toContainText('Pair, with a terminal')

  // Karl finds the invitation and joins; before that no app is open to him.
  await karl.goto('/shared')
  const sessions = karl.getByRole('list', { name: 'Sessions' })
  await checked(karl)
  await shot(karl, 'collab-shared', project)
  await sessions.getByRole('link', { name }).click()
  await expect(karl.getByRole('heading', { name, level: 1 })).toBeVisible()
  await expect(karl.getByRole('link', { name: 'Open VS Code' })).toHaveCount(0)
  await checked(karl)
  await shot(karl, 'collab-invited', project)
  await karl.getByRole('button', { name: 'Join session' }).click()
  await expect(karl.getByText('You are in: pair')).toBeVisible()
  await checked(karl)
  await shot(karl, 'collab-session', project)
  const open = async (whose: Page, app: string) => {
    const [tab] = await Promise.all([whose.waitForEvent('popup'), whose.getByRole('link', { name: app }).first().click()])
    return tab
  }
  const his = await open(karl, 'Open VS Code')
  // An own editor takes a moment to start; the page says so until it is there.
  const note = his.getByLabel('notes.md, open in everybody’s editor')
  await expect(note).toBeVisible({ timeout: 30_000 })
  await expect(his.getByRole('region', { name: 'Live collaboration' })).toContainText('Session with: Ines Ito (owner)')
  await note.fill('Karl: the curve now starts at one month.')
  await his.getByRole('button', { name: 'Save notes.md' }).click()
  await expect(note).toHaveValue('Karl: the curve now starts at one month.')
  await settled(his)
  await shot(his, 'collab-editor', project, false)

  // Lola watches: she sees what Karl wrote and cannot change it, whatever she sends.
  await lola.goto('/shared')
  await lola.getByRole('list', { name: 'Sessions' }).getByRole('link', { name }).click()
  await lola.getByRole('button', { name: 'Join session' }).click()
  await expect(lola.getByText('You can look at what is open, and change nothing.')).toBeVisible()
  await expect(lola.getByRole('link', { name: 'Open a terminal' })).toHaveCount(0)
  const hers = await open(lola, 'Open VS Code')
  const seen = hers.getByLabel('notes.md, open in everybody’s editor')
  await expect(seen).toHaveValue('Karl: the curve now starts at one month.', { timeout: 30_000 })
  await expect(seen).not.toBeEditable()
  await expect(hers.getByRole('region', { name: 'Live collaboration' })).toContainText('Session with: Ines Ito (owner), Karl Kaya (pair)')
  await expect(hers.getByRole('region', { name: 'Live collaboration' })).toContainText('You’re watching until')
  const status = await hers.evaluate(async () => (await fetch('', { method: 'POST', body: new URLSearchParams({ note: 'Lola was here' }) })).status)
  expect(status).toBe(403)

  // The owner sees both, takes the keyboard from Karl, and ends it for everyone.
  await expect(people.getByRole('listitem').filter({ hasText: 'Lola Lee' })).toContainText('Here')
  await checked(page)
  await page.locator('[data-tour="igloo-together"]').scrollIntoViewIfNeeded()
  await shot(page, 'collab-owner', project, false)
  await page.getByRole('button', { name: 'Change Karl Kaya to watch' }).click()
  await expect(page.getByText('Karl Kaya can only watch now.')).toBeVisible()
  await expect(karl.getByText('You are in: watch')).toBeVisible({ timeout: 15_000 })

  // Whoever runs the platform sees who is in it, and takes Lola out.
  const carol = await guest('Carol Clark')
  await carol.goto('/admin/live')
  await carol.getByRole('table', { name: 'Igloos' }).getByRole('row').filter({ hasText: name }).getByRole('button').first().click()
  const inside = carol.getByRole('dialog', { name }).getByRole('list', { name: 'Open sessions' })
  await expect(inside.getByRole('listitem').filter({ hasText: 'Lola Lee' })).toContainText('Lola Lee invited in, as watch')
  await settled(carol)
  expect((await scan(carol)).violations).toEqual([])
  await inside.scrollIntoViewIfNeeded()
  await shot(carol, 'collab-console', project, false)
  await inside.getByRole('button', { name: 'Take Lola Lee out of the session' }).click()
  await expect(inside.getByRole('listitem').filter({ hasText: 'Lola Lee' })).toHaveCount(0, { timeout: 15_000 })
  await expect(lola.getByRole('heading', { name: 'This session is over' })).toBeVisible({ timeout: 15_000 })

  await page.getByRole('button', { name: 'End session' }).click()
  await page.getByRole('dialog', { name: `End the session in ${name}` }).getByRole('button', { name: 'End session' }).click()
  await expect(page.getByText('The session is over. Only you are in this igloo now.')).toBeVisible()
  await expect(karl.getByRole('heading', { name: 'This session is over' })).toBeVisible({ timeout: 15_000 })
  await checked(karl)
  await his.reload()
  await expect(his.getByRole('heading', { name: 'Nothing to open here' })).toBeVisible()
})
