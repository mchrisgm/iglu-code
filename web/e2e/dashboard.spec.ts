import type { Page } from '@playwright/test'
import { expect, overflow, scan, settled, signInAs, test } from './helpers'

const shot = async (page: Page, name: string, project: string) => {
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/${name}-${project}.png`, fullPage: true })
}

// The two projects run side by side on one database, so each uses a person no
// other test makes igloos for: Kim (Developers and Analysts) and Sam (Analysts).
const people: Record<string, string> = { desktop: 'Kim Khan', 'phone-360': 'Sam Singh' }

test('an igloo shows as a card that can be stopped, started and deleted', async ({ page }, testInfo) => {
  test.slow() // a whole lifecycle: make, stop, start, finish twice, resume, delete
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
      body: JSON.stringify({ name: 'risk-model', description: 'Credit risk model', template_id: 'base', settings: {
          'igloos.cores': 2, 'igloos.memory_mb': 4096, 'igloos.disk_gb': 20, 'secrets.secret_names': ['market-data'],
          'workspace.apps': ['vscode', 'jupyterlab'], 'workspace.default_app': 'jupyterlab',
        },
      }),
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

  // A secret was chosen, so Refresh secrets fetches it again from the vault (spec §12.10).
  await card.getByText('More', { exact: true }).click()
  await card.getByRole('button', { name: 'Refresh secrets' }).click()
  await expect(card.getByText('Secrets refreshed. New terminals get the new values.')).toHaveRole('status')
  await shot(page, 'dashboard-refresh-secrets', project)

  // Open takes the owner to the default app, JupyterLab, on its own address, in a new tab (spec §12.15).
  const [workspace] = await Promise.all([page.waitForEvent('popup'), card.getByRole('link', { name: 'Open risk-model in JupyterLab in a new tab' }).click()])
  await expect(workspace.getByRole('heading', { name: 'risk-model' })).toBeVisible()
  await expect(workspace.getByText('A real igloo shows its JupyterLab at this address.')).toBeVisible()
  expect(new URL(workspace.url()).pathname).toMatch(/^\/w\/[a-z2-7]{12}--jupyter\/$/)
  expect((await scan(workspace)).violations).toEqual([])
  await shot(workspace, 'workspace-mock', project)
  // The other apps are a menu away, each on its own address.
  await card.getByText('Other apps').click()
  await shot(page, 'dashboard-open-apps', project)
  const [editor] = await Promise.all([page.waitForEvent('popup'), card.getByRole('link', { name: 'VS Code' }).click()])
  await expect(editor.getByText('A real igloo shows its code-server at this address.')).toBeVisible()
  expect(new URL(editor.url()).pathname).toMatch(/^\/w\/[a-z2-7]{12}\/$/)
  await editor.close()
  await card.getByText('Other apps').click()

  // An editor's deep link to Finish opens the dialog on the card, then leaves the address clean (spec §12.20).
  const id = (await card.getByRole('link', { name: 'risk-model', exact: true }).getAttribute('href'))!.split('/').pop()
  await page.goto(`/igloos/${id}?action=finish&source=editor`)
  const fromEditor = page.getByRole('dialog', { name: 'Finish work on risk-model?' })
  await expect(fromEditor).toBeVisible()
  await expect(page).toHaveURL(/\/$/)
  await fromEditor.getByRole('button', { name: 'Cancel' }).click()
  await expect(fromEditor).toBeHidden()

  await card.getByRole('button', { name: 'Stop' }).click()
  await expect(card).toContainText('Stopped', { timeout: 20_000 })
  // The workspace tab says so, and offers the way back.
  await workspace.reload()
  await expect(workspace.getByRole('heading', { name: 'risk-model is stopped' })).toBeVisible()
  await expect(workspace.getByRole('link', { name: 'Start it?' })).toBeVisible()
  expect((await scan(workspace)).violations).toEqual([])
  await shot(workspace, 'workspace-stopped', project)
  await workspace.close()
  await expect(page.getByRole('status').filter({ hasText: 'risk-model is stopped.' })).toBeAttached()
  await card.getByRole('button', { name: 'Start' }).click()
  await expect(card).toContainText('Running', { timeout: 20_000 })

  // Patch now installs the security updates and tells the owner what changed (spec §12.7).
  await card.getByText('More', { exact: true }).click()
  await card.getByRole('button', { name: 'Patch now' }).click()
  await expect(card).toContainText('Running', { timeout: 20_000 })
  await expect
    .poll(async () => page.evaluate(async () => JSON.stringify(await (await fetch('/api/notifications')).json())), { timeout: 20_000 })
    .toContain('2 packages updated: libexample1 1.2.3-1')
  // The notice comes just before the igloo leaves configuring; Finish waits for that.
  await expect
    .poll(async () => page.evaluate(async () => ((await (await fetch('/api/igloos')).json()) as { igloos: { name: string; status: string }[] }).igloos.find((i) => i.name === 'risk-model')?.status), { timeout: 20_000 })
    .toBe('running')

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

  // Finish again, then resume from the first save point: the later one goes, after a confirmation naming it.
  // Right after a resume the agent may not have answered the unsaved-work check yet; the first Finish covers the warning.
  await card.getByRole('button', { name: 'Finish work' }).click()
  await finish.getByRole('button', { name: /^(Save anyway|Finish work)$/ }).click()
  await expect(card).toContainText('Saved', { timeout: 20_000 })
  await card.getByRole('button', { name: 'Save points' }).click()
  const points = page.getByRole('dialog', { name: 'Save points of risk-model' })
  const rows = points.getByRole('list', { name: 'Save points' }).getByRole('listitem')
  await expect(rows).toHaveCount(3) // two saves and base
  await expect(rows.nth(1)).toContainText('End of day')
  await expect(points.getByRole('heading', { name: 'Backups' })).toBeVisible()
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'dashboard-save-points', project)
  await rows.nth(1).getByRole('button', { name: /^Resume from/ }).click()
  const confirmResume = page.getByRole('dialog', { name: 'Resume from this save point?' })
  await expect(confirmResume).toContainText('These later save points are deleted too')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  await shot(page, 'dashboard-resume-from', project)
  await confirmResume.getByRole('button', { name: 'Resume from here' }).click()
  await expect(confirmResume).toBeHidden()
  await expect(card).toContainText('Running', { timeout: 20_000 })

  await card.getByText('More', { exact: true }).click()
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

test('an igloo on an old template version shows the update and the blocked warning', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  const igloo = (name: string, extra: object) => ({
    id: name === 'pricing' ? '00000000-0000-4000-8000-000000000001' : '00000000-0000-4000-8000-000000000002', owner_id: '00000000-0000-4000-8000-000000000003',
    name, description: '', status: 'stopped', status_detail: '', error: '', template_id: 'base', template_version: '2026.11.1',
    created_at: new Date().toISOString(), status_at: new Date().toISOString(), repos: [], settings: {}, policy_versions: [], apps: [{ app: 'vscode', state: 'running', error: '' }], ...extra,
  })
  // Made-up igloos: the mock builds new ones from the current version only.
  await page.route('**/api/igloos', (route) =>
    route.request().method() === 'GET'
      ? route.fulfill({ json: { igloos: [igloo('pricing', { template_update: '2026.12.1' }), igloo('old-model', { template_blocked_until: '2099-01-05T00:00:00Z' })] } })
      : route.continue(),
  )
  await signInAs(page, 'Microsoft', 'Erin Evans')
  const card = (name: string) => page.getByRole('listitem').filter({ has: page.getByRole('heading', { name }) })
  await expect(card('pricing')).toContainText('Update available: 2026.12.1')
  await expect(card('pricing')).not.toContainText('blocked')
  await expect(card('old-model')).toContainText(/Its template version is blocked\. It will be saved and stopped on .*2099/)
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'dashboard-template-notes', project)
})

test('moving an igloo to its template’s newer version, then deleting the old one', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  const ids = { pricing: '00000000-0000-4000-8000-000000000011', 'pricing-2': '00000000-0000-4000-8000-000000000012' }
  const igloo = (name: keyof typeof ids, extra: object) => ({
    id: ids[name], owner_id: '00000000-0000-4000-8000-000000000003', name, description: '', status: 'running', status_detail: '', error: '',
    template_id: 'base', template_version: '2026.11.1', created_at: new Date().toISOString(), status_at: new Date().toISOString(), repos: [], settings: {}, policy_versions: [], apps: [{ app: 'vscode', state: 'running', error: '' }], ...extra,
  })
  // Made-up igloos: the mock builds new ones from the current version only, so it has nothing to move.
  let moved = false
  let asked: unknown
  await page.route('**/api/igloos', (route) =>
    route.fulfill({
      json: {
        igloos: moved
          ? [igloo('pricing-2', { template_version: '2026.12.1', moved_from: ids.pricing }), igloo('pricing', { template_update: '2026.12.1' })]
          : [igloo('pricing', { template_update: '2026.12.1' })],
      },
    }),
  )
  await page.route(`**/api/igloos/${ids.pricing}/move`, (route) => {
    asked = route.request().postDataJSON()
    moved = true
    return route.fulfill({ status: 202, json: igloo('pricing-2', { status: 'queued', template_version: '2026.12.1' }) })
  })
  await signInAs(page, 'Microsoft', 'Erin Evans')
  const card = (name: string) => page.getByRole('listitem').filter({ has: page.getByRole('heading', { name, exact: true }) })

  await card('pricing').getByRole('button', { name: 'Move to new version' }).click()
  const dialog = page.getByRole('dialog', { name: 'Move pricing to base 2026.12.1?' })
  await expect(dialog.getByRole('textbox', { name: 'Name of the new igloo' })).toHaveValue('pricing-2')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  await shot(page, 'dashboard-move', project)
  await dialog.getByRole('button', { name: 'Move' }).click()
  await expect(dialog).toBeHidden()
  expect(asked).toEqual({ name: 'pricing-2' })

  await expect(card('pricing-2')).toContainText('Your work was copied from pricing. Check it, then delete pricing.')
  await expect(card('pricing')).not.toContainText('copied')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'dashboard-moved', project)
  await card('pricing-2').getByRole('button', { name: 'Delete pricing' }).click()
  await expect(page.getByRole('dialog', { name: 'Delete pricing?' })).toBeVisible()
})
