import type { Page } from '@playwright/test'
import { expect, overflow, scan, settled, signInAs, test } from './helpers'

const shot = async (page: Page, name: string, project: string) => {
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/${name}-${project}.png`, fullPage: true })
}

// People no other test makes igloos for, one per project: both may clone the
// Azure DevOps repositories and make up to four igloos.
const people: Record<string, string> = { desktop: 'Alice Adams', 'phone-360': 'Bob Brown' }

const removeAll = (page: Page) =>
  page.evaluate(async () => {
    const list = async () => ((await (await fetch('/api/igloos')).json()) as { igloos: { id: string; name: string }[] }).igloos
    for (const i of await list()) await fetch(`/api/igloos/${i.id}?confirm=${i.name}`, { method: 'DELETE' })
    for (let tries = 0; (await list()).length > 0 && tries < 100; tries++) await new Promise((r) => setTimeout(r, 200))
    const { presets } = (await (await fetch('/api/me/igloo-presets')).json()) as { presets: { id: string }[] }
    for (const p of presets) await fetch(`/api/me/igloo-presets/${p.id}`, { method: 'DELETE' })
  })

test('the new-igloo dialog offers only what the person may choose and follows the igloo to Ready', async ({ page }, testInfo) => {
  test.slow()
  const project = testInfo.project.name
  await signInAs(page, 'Microsoft', people[project])
  await expect(page.getByRole('heading', { name: 'Dashboard' })).toBeVisible()
  await removeAll(page)
  await page.reload()

  await page.getByRole('button', { name: 'New igloo' }).click()
  const dialog = page.getByRole('dialog', { name: 'New igloo' })
  await dialog.getByRole('combobox', { name: 'Repository' }).selectOption({ label: 'firm/QuantResearch/pricing' })
  await expect(dialog.getByRole('textbox', { name: 'Name' })).toHaveValue('pricing')
  await expect(dialog.getByRole('combobox', { name: 'Branch' })).toBeEnabled()
  // The template card names the version and its newest scan (spec §12.7).
  const base = dialog.locator('[data-tour="new-igloo-templates"] label').filter({ hasText: 'Base' })
  await expect(base).toContainText('2026.12.1')
  await expect(base).toContainText('Vulnerabilities: 1 high, 3 medium, 12 low')
  if (process.env.IGLU_SCREENSHOTS === '1') await dialog.locator('[data-tour="new-igloo-templates"]').screenshot({ path: `../docs/screenshots/new-igloo-template-${project}.png` })

  // Languages (spec §12.22): the policy's defaults picked, only allowed and
  // published versions offered (Python 3.12.7 is blocked, 3.14 unpublished).
  const python = dialog.getByRole('combobox', { name: 'Python' })
  await expect(python).toHaveValue('3.12.8')
  await expect(python.locator('option').first()).toHaveText('None')
  await expect(python.locator('option', { hasText: '3.12.8' })).toHaveText('3.12.8 · default')
  await expect(python.locator('option', { hasText: /3\.12\.7|3\.14/ })).toHaveCount(0)
  // The oldest offered: for Bob, deprecated 3.11 with its end-of-life date.
  await python.selectOption((await python.locator('option').last().getAttribute('value')) ?? '')
  if (process.env.IGLU_SCREENSHOTS === '1') await dialog.locator('[data-tour="new-igloo-languages"]').screenshot({ path: `../docs/screenshots/new-igloo-languages-${project}.png` })

  // A size within the entitlement; the summary says where the caps come from.
  const cores = dialog.getByRole('spinbutton', { name: 'Cores per igloo' })
  await cores.fill('2')
  await dialog.getByRole('spinbutton', { name: 'Memory per igloo (MB)' }).fill('4096')
  await dialog.getByRole('spinbutton', { name: 'Disk per igloo (GB)' }).fill('20')
  const summary = dialog.getByRole('complementary', { name: 'Summary' })
  await expect(summary).toContainText('This igloo will be able to…')
  await expect(summary).toContainText('Cores per igloo: 2')
  await expect(summary).toContainText(/From: \w+, policy [\w-]+ v\d+/)
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'new-igloo', project)

  // Saved as a preset, and used again after a change.
  await summary.getByRole('button', { name: 'Save as my preset' }).click()
  const save = page.getByRole('dialog', { name: 'Save as my preset' })
  await save.getByRole('textbox', { name: 'Preset name' }).fill('Small')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  await shot(page, 'new-igloo-preset', project)
  await save.getByRole('button', { name: 'Save preset' }).click()
  await expect(save).toBeHidden()
  await cores.fill('3')
  await summary.getByRole('combobox', { name: 'Start from a preset' }).selectOption({ label: 'Small' })
  await expect(cores).toHaveValue('2')

  // More than the entitlement is refused by the live check, and Create waits.
  const create = dialog.getByRole('button', { name: 'Create igloo' })
  await cores.fill('99')
  await expect(dialog.getByText('This is beyond what you may choose.')).toBeVisible()
  await expect(create).toBeDisabled()
  await cores.fill('2')
  await expect(create).toBeEnabled()

  // Escape with changes asks first.
  await page.keyboard.press('Escape')
  const discard = page.getByRole('dialog', { name: 'Discard this igloo?' })
  await expect(discard).toBeVisible()
  await discard.getByRole('button', { name: 'Keep editing' }).click()
  await expect(discard).toBeHidden()
  await expect(dialog).toBeVisible()

  await create.click()
  const making = page.getByRole('dialog', { name: 'Making pricing' })
  await expect(making.getByRole('listitem').first()).toContainText('Queued')
  await expect(making.getByText('pricing is ready.')).toBeVisible({ timeout: 30_000 })
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  await shot(page, 'new-igloo-progress', project)
  await making.getByRole('button', { name: 'Close', exact: true }).last().click()
  await expect(making).toBeHidden()

  const card = page.getByRole('listitem').filter({ has: page.getByRole('heading', { name: 'pricing' }) })
  await expect(card).toContainText('Running')
  await expect(card).toContainText('2 cores · 4 GB memory · 20 GB disk')
  await expect(card).toContainText('firm/QuantResearch/pricing')

  // Edit settings (spec §5.4): the dialog reopens with the current values and says what waits for a restart.
  await card.getByRole('button', { name: 'Edit settings' }).click()
  const edit = page.getByRole('dialog', { name: 'Edit settings of pricing' })
  const editCores = edit.getByRole('spinbutton', { name: 'Cores per igloo' })
  await expect(editCores).toHaveValue('2')
  await expect(edit.getByRole('textbox', { name: 'Name' })).toHaveCount(0)
  const saveSettings = edit.getByRole('button', { name: 'Save settings' })
  await expect(saveSettings).toBeDisabled()
  await editCores.fill('3')
  await expect(edit.getByText('Cores per igloo takes effect when pricing restarts.')).toBeVisible()
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'edit-igloo', project)
  await saveSettings.click()
  await expect(edit).toBeHidden()
  await expect(card).toContainText('3 cores · 4 GB memory · 20 GB disk')
  await expect(card.getByText('Settings saved. One change waits for a restart.')).toBeVisible()
  await shot(page, 'edit-igloo-saved', project)
  await card.getByRole('button', { name: 'Restart now' }).click()
  await expect(card.getByText('Settings saved.')).toBeHidden()
  await expect(card).toContainText('Running', { timeout: 30_000 })

  // Languages in Edit settings (spec §12.22): Alice's 3.12 may move to 3.13;
  // Bob's deprecated 3.11 shows its end of life and may move to 3.12.
  await card.getByRole('button', { name: 'Edit settings' }).click()
  const languages = edit.locator('[data-tour="igloo-languages"]')
  const from = project === 'desktop' ? '3.12.8' : '3.11.11'
  const to = project === 'desktop' ? '3.13.1' : '3.12.8'
  await expect(languages).toContainText(`Python ${from}`)
  if (project !== 'desktop') await expect(languages).toContainText('Deprecated, end of life')
  const upgradeButton = languages.getByRole('button', { name: project === 'desktop' ? 'Upgrade Python 3.12 → 3.13' : 'Upgrade Python 3.11 → 3.12' })
  await upgradeButton.click()
  const confirm = edit.locator('[data-tour="igloo-upgrade-confirm"]')
  await expect(confirm).toContainText(`Python ${from} stays installed; new shells and kernels use ${to}.`)
  const go = confirm.getByRole('button', { name: /^Upgrade( anyway)?$/ })
  await expect(go).toBeEnabled()
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  if (process.env.IGLU_SCREENSHOTS === '1') await languages.screenshot({ path: `../docs/screenshots/igloo-upgrade-language-${project}.png` })
  await go.click()
  await expect(edit).toBeHidden()
  await expect(card).toContainText('Running', { timeout: 30_000 })
  await card.getByRole('button', { name: 'Edit settings' }).click()
  await expect(languages).toContainText(`Python ${to}`)
  await expect(languages.getByRole('button', { name: /^Upgrade Python/ })).toHaveCount(0)
  await page.keyboard.press('Escape')
  await removeAll(page)
})
