import type { Page } from '@playwright/test'
import { expect, freshIgloo, overflow, scan, settled, signInAs, test } from './helpers'

const checked = async (page: Page, name: string, project: string) => {
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBeLessThanOrEqual(0)
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/${name}-${project}.png`, fullPage: true })
}

/** Lets days pass for an igloo; Iglu then looks after its archive as it does every minute. */
const age = async (page: Page, igloo: string, days: number) =>
  expect(
    await page.evaluate(
      async (body) => (await fetch('/api/mock/igloo-age', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) })).status,
      { igloo, days },
    ),
  ).toBe(204)

test('a saved igloo moves to the archive, resumes from it, and is deleted with it', async ({ page }, testInfo) => {
  test.slow()
  const project = testInfo.project.name
  const name = `${project}-backtest`
  // The other screen size may be signing Noor in at this very moment.
  await expect(async () => {
    await signInAs(page, 'Microsoft', 'Noor Nasser')
    await expect(page.getByRole('heading', { name: 'Dashboard' })).toBeVisible()
  }).toPass({ timeout: 40_000 })
  const id = await freshIgloo(page, name)
  await page.reload()

  const card = page.getByRole('listitem').filter({ has: page.getByRole('heading', { name }) })
  const finish = async () => {
    await card.getByRole('button', { name: 'Finish work' }).click()
    const dialog = page.getByRole('dialog')
    await dialog.getByRole('button', { name: /^(Save|Finish)/ }).last().click()
    await expect(dialog).toBeHidden()
    await expect(card).toContainText('Saved', { timeout: 40_000 })
  }
  await finish()

  // Two weeks on, its owner is told first, and three days later it is archived.
  await age(page, id, 20)
  await page.goto('/notifications')
  await expect(page.getByText(new RegExp(`${name} moves to the archive on`)).first()).toBeVisible()
  await age(page, id, 4)
  await page.goto('/')
  await expect(page.getByRole('list', { name: 'Archived igloos' })).toContainText(name, { timeout: 40_000 })
  await expect(card).toContainText(/Archived on .*, taking 2 GB\. Resuming it takes a few minutes\. It is deleted on .* unless you resume it before then\./)
  await expect(card.getByRole('button', { name: 'Save points' })).toHaveCount(0)
  await checked(page, 'archive-dashboard', project)

  // Its page says the same, and shows no charts of what it no longer has.
  await card.getByRole('link', { name, exact: true }).click()
  await expect(page.getByRole('heading', { name, level: 1 })).toBeVisible()
  await expect(page.getByText(/It is deleted on .* unless you resume it before then\./)).toBeVisible()
  await expect(page.getByText('In the archive')).toBeVisible()
  await checked(page, 'archive-page', project)
  await page.getByRole('link', { name: 'Resume it on the Dashboard' }).click()

  // Resume restores it into a new container.
  await card.getByRole('button', { name: 'Resume' }).click()
  await expect(card).toContainText('Running', { timeout: 60_000 })
  await expect(card).not.toContainText('Archived on')
  await expect(card.getByRole('button', { name: 'Finish work' })).toBeVisible()

  // Left alone again, it is archived, its owner is warned twice, and it goes.
  await finish()
  await age(page, id, 20)
  await age(page, id, 4)
  await page.reload()
  await expect(card).toContainText('Archived on', { timeout: 40_000 })
  await age(page, id, 80)
  await page.goto('/notifications')
  await expect(page.getByText(new RegExp(`${name} is deleted on`)).first()).toBeVisible()
  await checked(page, 'archive-warning', project)
  await age(page, id, 9)
  await age(page, id, 4)
  await page.goto('/')
  await expect(card).toHaveCount(0, { timeout: 40_000 })
})
