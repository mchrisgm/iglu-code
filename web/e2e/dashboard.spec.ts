import type { Page } from '@playwright/test'
import { expect, overflow, scan, settled, signInAs, test } from './helpers'

const shot = async (page: Page, name: string, project: string) => {
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/${name}-${project}.png`, fullPage: true })
}

// The two projects run side by side on one database, so each uses a person no
// other test makes igloos for: Kim (Developers and Analysts) and Sam (Analysts).
const people: Record<string, string> = { desktop: 'Kim Khan', 'phone-360': 'Sam Singh' }

test('an igloo shows as a card that can be stopped, started and deleted', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  await signInAs(page, 'Microsoft', people[project])
  await expect(page.getByRole('heading', { name: 'Dashboard' })).toBeVisible()

  // Start from no igloos, whatever an earlier run left, then make one.
  const made = await page.evaluate(async () => {
    const list = async () => ((await (await fetch('/api/igloos')).json()) as { igloos: { id: string; name: string }[] }).igloos
    for (const i of await list()) await fetch(`/api/igloos/${i.id}?confirm=${i.name}`, { method: 'DELETE' })
    for (let tries = 0; (await list()).length > 0 && tries < 100; tries++) await new Promise((r) => setTimeout(r, 200))
    const res = await fetch('/api/igloos', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ name: 'risk-model', description: 'Credit risk model', template_id: 'base', settings: { 'igloos.cores': 2, 'igloos.memory_mb': 4096, 'igloos.disk_gb': 20 } }),
    })
    return res.status
  })
  expect(made).toBe(202)
  await page.reload()

  const card = page.getByRole('listitem').filter({ has: page.getByRole('heading', { name: 'risk-model' }) })
  await expect(card).toContainText('Running', { timeout: 20_000 })
  await expect(card).toContainText('2 cores · 4 GB memory · 20 GB disk')
  await expect(card).toContainText('Blank workspace')
  await expect(card).toContainText(/Ends in \d+ days/)
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'dashboard-igloo', project)

  await card.getByRole('button', { name: 'Stop' }).click()
  await expect(card).toContainText('Stopped', { timeout: 20_000 })
  await expect(page.getByRole('status').filter({ hasText: 'risk-model is stopped.' })).toBeAttached()
  await card.getByRole('button', { name: 'Start' }).click()
  await expect(card).toContainText('Running', { timeout: 20_000 })

  // Finish work warns about work on no remote (the mock agent always holds some), saves and stops.
  await card.getByRole('button', { name: 'Finish work' }).click()
  const finish = page.getByRole('dialog', { name: 'Finish work on risk-model?' })
  await expect(finish.getByRole('alert')).toContainText('notes on main: 2 changed files')
  await expect(finish.getByRole('alert')).toContainText('draft.md, ideas.md')
  await finish.getByRole('textbox', { name: 'Note' }).fill('End of day')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'dashboard-finish', project)
  await finish.getByRole('button', { name: 'Save anyway' }).click()
  await expect(finish).toBeHidden()
  await expect(card).toContainText('Saved', { timeout: 20_000 })
  await card.getByRole('button', { name: 'Resume' }).click()
  await expect(card).toContainText('Running', { timeout: 20_000 })

  await card.getByRole('button', { name: 'Delete' }).click()
  const dialog = page.getByRole('dialog', { name: 'Delete risk-model?' })
  const confirm = dialog.getByRole('button', { name: 'Delete igloo' })
  await expect(confirm).toBeDisabled()
  await expect(dialog.getByRole('alert')).toContainText('Deleting the igloo loses it')
  await dialog.getByRole('textbox', { name: 'Type risk-model to confirm' }).fill('risk-model')
  await expect(confirm).toBeEnabled()
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  await shot(page, 'dashboard-delete', project)
  await confirm.click()
  await expect(dialog).toBeHidden()
  await expect(page.getByText('No igloos yet')).toBeVisible({ timeout: 20_000 })
})
