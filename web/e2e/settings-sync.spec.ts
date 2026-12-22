import { readFile } from 'node:fs/promises'
import type { Page } from '@playwright/test'
import { expect, freshIgloo, overflow, removeIgloo, scan, settled, signInAs, test } from './helpers'

// Editor settings and dotfiles that follow a person from igloo to igloo
// (spec §26.1, §26.2), against the mock agents.

const call = (page: Page, method: string, path: string, body?: object) =>
  page.evaluate(async ([method, path, body]) => {
    const res = await fetch(path, { method, headers: { 'Content-Type': 'application/json' }, body })
    return res.ok ? '' : `${res.status} ${await res.text()}`
  }, [method, path, body && JSON.stringify(body)] as const)

test('editor settings and dotfiles go from one igloo to the next', async ({ page }, testInfo) => {
  test.skip(testInfo.project.name !== 'desktop', 'one person’s settings are shared by every window size')
  test.slow() // two igloos
  const editor = page.locator('[data-tour="profile-editor-settings"]')
  const dotfiles = page.locator('[data-tour="profile-dotfiles"]')
  const shot = async (name: string) => {
    for (const [size, width] of [['desktop', 1280], ['phone-360', 360]] as const) {
      await page.setViewportSize({ width, height: 800 })
      expect(await overflow(page)).toBeLessThanOrEqual(0)
      if (process.env.IGLU_SCREENSHOTS === '1') {
        await editor.screenshot({ path: `../docs/screenshots/${name}-editor-settings-${size}.png` })
        await dotfiles.screenshot({ path: `../docs/screenshots/${name}-dotfiles-${size}.png` })
      }
    }
    await page.setViewportSize({ width: 1280, height: 800 })
  }

  await signInAs(page, 'Microsoft', 'Wes Wong')
  await expect(page.getByRole('heading', { name: 'Dashboard' })).toBeVisible()
  await call(page, 'DELETE', '/api/me/settings-sync')
  await call(page, 'DELETE', '/api/me/dotfiles')
  try {
    await page.goto('/profile')
    await expect(editor.getByText('No editor settings saved yet')).toBeVisible()
    await dotfiles.getByRole('button', { name: 'Choose a repository' }).click()
    const choosing = page.getByRole('dialog', { name: 'Choose your dotfiles repository' })
    await choosing.getByRole('button', { name: 'Save' }).click()
    await expect(choosing.getByText('Choose a repository.')).toBeVisible()
    await choosing.getByLabel('Repository').selectOption({ label: 'firm/QuantResearch/risk-models' })
    await choosing.getByLabel('Script').fill('../outside.sh')
    await choosing.getByRole('button', { name: 'Save' }).click()
    await expect(choosing.getByText('The script must be a path inside the repository')).toBeVisible()
    await settled(page)
    expect((await scan(page)).violations).toEqual([])
    if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: '../docs/screenshots/dotfiles-dialog-desktop.png' })
    await choosing.getByLabel('Script').fill('setup/install.sh')
    await choosing.getByRole('button', { name: 'Save' }).click()
    await expect(dotfiles.getByText('firm/QuantResearch/risk-models saved.')).toBeFocused()
    await expect(dotfiles.getByText('Runs setup/install.sh if it is there')).toBeVisible()

    // The first igloo's editor settings are saved when the work is finished.
    const first = await freshIgloo(page, 'sync-one')
    expect(await call(page, 'POST', `/api/igloos/${first}/finish`, { save_anyway: true })).toBe('')
    await expect
      .poll(() => page.evaluate(async () => ((await (await fetch('/api/me/settings-sync')).json()) as { versions: unknown[] }).versions.length), { timeout: 30_000 })
      .toBe(1)
    await page.reload()
    await expect(editor.getByLabel('Version', { exact: true })).toContainText('from sync-one (new igloos start with this)')
    await editor.getByText('settings.json', { exact: true }).click()
    await expect(editor.getByLabel('settings.json', { exact: true })).toContainText('editor.')
    await expect(editor.getByText('redhat.vscode-yaml, vscodevim.vim')).toBeVisible()
    const downloading = page.waitForEvent('download')
    await editor.getByRole('button', { name: 'Download settings.json' }).click()
    const file = await downloading
    expect(file.suggestedFilename()).toBe('settings.json')
    expect(JSON.parse(await readFile(await file.path(), 'utf8'))).toHaveProperty(['editor.fontSize'])
    await settled(page)
    expect((await scan(page, '[data-tour="profile-editor-settings"]', '[data-tour="profile-dotfiles"]')).violations).toEqual([])
    await shot('profile')

    // The second starts with them, less what its policy does not allow.
    const second = await freshIgloo(page, 'sync-two')
    await page.goto(`/igloos/${second}`)
    const events = page.getByRole('list', { name: 'Events, newest first' })
    await expect(async () => {
      await page.reload()
      await expect(events).toContainText('Applied dotfiles from firm/QuantResearch/risk-models: ran setup/install.sh', { timeout: 2_000 })
      await expect(events).toContainText('Installed editor extensions: redhat.vscode-yaml. Skipped by policy: vscodevim.vim.', { timeout: 2_000 })
    }).toPass({ timeout: 40_000 }) // Iglu looks every 15 s
    await expect(events).toContainText('Brought in editor settings')
    await events.getByText('What the script printed').click()
    await expect(events.getByLabel('What the script printed')).toContainText('Linking .bashrc')
    if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: '../docs/screenshots/igloo-settings-events-desktop.png', fullPage: true })

    await page.goto('/profile')
    await dotfiles.getByRole('button', { name: 'Remove your dotfiles repository' }).click()
    await expect(dotfiles.getByText('No dotfiles repository')).toBeVisible()
    await editor.getByRole('button', { name: 'Clear synced settings' }).click()
    await page.getByRole('dialog', { name: 'Clear synced settings' }).getByRole('button', { name: 'Clear settings' }).click()
    await expect(editor.getByText('Synced settings cleared.')).toBeFocused()
    await expect(editor.getByText('No editor settings saved yet')).toBeVisible()
  } finally {
    // Wes may run two igloos, and hosting.spec.ts needs both.
    await page.goto('/')
    await removeIgloo(page, 'sync-one')
    await removeIgloo(page, 'sync-two')
  }
})

const version = (id: string, day: number, igloo: string) => ({
  id: `00000000-0000-4000-8000-00000000000${id}`,
  updated_at: `2026-12-${day}T09:30:00Z`,
  igloo,
  files: [{ name: 'settings.json', text: `{"editor.fontSize": ${10 + day}}` }],
  extensions: [],
})

test('a person goes back to an earlier version of their editor settings', async ({ page }) => {
  let versions = [version('2', 21, 'pricing'), version('1', 18, 'risk-model')]
  let fail = true
  await page.route('**/api/me/settings-sync', async (route) => {
    if (route.request().method() === 'GET') return fail ? route.fulfill({ status: 500, json: {} }) : route.fulfill({ json: { allowed: true, can_download: false, keeps: 5, versions } })
    expect(route.request().postDataJSON()).toEqual({ version_id: versions[1].id })
    versions = [versions[1], versions[0]]
    await route.fulfill({ status: 204 })
  })
  await signInAs(page, 'Microsoft', 'Wes Wong')
  await expect(page.getByRole('heading', { name: 'Dashboard' })).toBeVisible()
  await page.goto('/profile')
  const editor = page.locator('[data-tour="profile-editor-settings"]')
  await expect(editor.getByText('Can’t load your editor settings')).toBeVisible()
  fail = false
  await editor.getByRole('button', { name: 'Try again' }).click()

  await expect(editor.getByRole('button', { name: 'Start new igloos with this version' })).toHaveCount(0)
  await editor.getByLabel('Version', { exact: true }).selectOption({ index: 1 })
  await editor.getByText('settings.json', { exact: true }).click()
  await expect(editor.getByLabel('settings.json', { exact: true })).toContainText('28')
  await expect(editor.getByRole('button', { name: 'Download settings.json' })).toHaveCount(0)
  await editor.getByRole('button', { name: 'Start new igloos with this version' }).click()
  await expect(editor.getByText('New igloos start with the version of')).toBeFocused()
  await expect(editor.getByLabel('Version', { exact: true }).locator('option').first()).toContainText('from risk-model (new igloos start with this)')
})
