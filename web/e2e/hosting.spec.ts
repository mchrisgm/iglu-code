import type { Page } from '@playwright/test'
import { expect, overflow, scan, settled, signInAs, test } from './helpers'

const shot = async (page: Page, name: string, project: string) => {
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/${name}-${project}.png`, fullPage: true })
}

// Wes (Developers, so Hosting-Firm) is in no other test but cli.spec.ts, which deletes its igloo; each screen size hosts from its own.
const tag = (project: string) => (project === 'desktop' ? 'desk' : 'phone')

/** A running igloo of Wes's named name, made afresh, whose sites may be shown to chosen Iglu users. */
async function freshIgloo(page: Page, name: string) {
  const made = await page.evaluate(async (name) => {
    const list = async () => ((await (await fetch('/api/igloos')).json()) as { igloos: { id: string; name: string }[] }).igloos
    for (const i of (await list()).filter((i) => i.name === name)) await fetch(`/api/igloos/${i.id}?confirm=${i.name}`, { method: 'DELETE' })
    for (let tries = 0; (await list()).some((i) => i.name === name) && tries < 100; tries++) await new Promise((r) => setTimeout(r, 200))
    const res = await fetch('/api/igloos', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        name,
        description: 'Hosting',
        template_id: 'base',
        settings: { 'igloos.cores': 2, 'igloos.memory_mb': 4096, 'igloos.disk_gb': 20, 'hosting.max_exposure': 'iglu_users', 'hosting.audience': 'any_user' },
      }),
    })
    return `${res.status} ${await res.text()}`
  }, name)
  expect(made).toMatch(/^202/)
}

test('an owner names a running server, shares it, and the edge lets the audience in', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  const igloo = `host-${tag(project)}`
  const site = `wes-app-${tag(project)}`
  await signInAs(page, 'Microsoft', 'Wes Wong')
  await expect(page.getByRole('heading', { name: 'Dashboard' })).toBeVisible()
  // A site left by an earlier run would hold the name for its cooldown; a new run uses its own.
  await freshIgloo(page, igloo)
  await page.reload()
  const card = page.getByRole('listitem').filter({ has: page.getByRole('heading', { name: igloo }) })
  await expect(card).toContainText('Running', { timeout: 20_000 })
  await card.getByRole('link', { name: igloo, exact: true }).click()

  await page.getByRole('link', { name: 'Hosting' }).click()
  const detected = page.getByRole('list', { name: 'Detected servers' })
  await expect(detected.getByRole('listitem').filter({ hasText: '8501 · streamlit' })).toBeVisible()
  await expect(detected.getByRole('link', { name: 'Preview' }).first()).toHaveAttribute('href', /\/open\?port=8501$/)
  await expect(page.getByText('No sites yet')).toBeVisible()
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBeLessThanOrEqual(0)
  await shot(page, 'hosting-tab', project)

  // An editor's "Name this port" link opens the dialog pre-filled, then leaves the address clean (spec §12.20).
  await page.goto(`${new URL(page.url()).pathname}?action=host-port&port=9000&source=editor`)
  const linked = page.getByRole('dialog', { name: 'Host a site' })
  await expect(linked.getByRole('textbox', { name: 'Port' })).toHaveValue('9000')
  await expect(page).toHaveURL(/\?tab=hosting$/)
  await linked.getByRole('button', { name: 'Cancel' }).click()
  await expect(linked).toBeHidden()

  await detected.getByRole('listitem').filter({ hasText: '8501 · streamlit' }).getByRole('button', { name: 'Name it…' }).click()
  const dialog = page.getByRole('dialog', { name: 'Host a site' })
  await expect(dialog.getByRole('textbox', { name: 'Name' })).toHaveValue('streamlit-8501')
  const name = dialog.getByRole('textbox', { name: 'Name' })
  await name.fill(`${site}-${Date.now().toString(36)}`)
  const chosen = await name.inputValue()
  await expect(dialog.getByText(`Its address: http://${chosen}.apps.localhost:8787/`)).toBeVisible()
  await dialog.getByRole('combobox', { name: 'Who can open it' }).selectOption({ label: 'Chosen Iglu users' })
  await dialog.getByRole('textbox', { name: 'Find people or groups' }).fill('alice')
  await dialog.getByRole('button', { name: 'Alice Adams' }).click()
  await expect(dialog.getByRole('list', { name: 'Chosen' })).toContainText('Alice Adams')
  await expect(dialog.getByText(/^Who can open this: 1 person, on the firm network\. Same rules as this igloo\.$/)).toBeVisible()
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  await shot(page, 'hosting-dialog', project)
  await dialog.getByRole('button', { name: 'Host it' }).click()
  await expect(dialog).toBeHidden()

  const sites = page.getByRole('list', { name: 'This igloo’s sites' })
  await expect(sites.getByRole('link', { name: chosen, exact: true })).toBeVisible()
  await sites.getByRole('link', { name: chosen, exact: true }).click()
  await expect(page.getByRole('heading', { name: chosen, level: 1 })).toBeVisible()
  const address = `http://${chosen}.apps.localhost:8787/`
  await expect(page.getByRole('region', { name: 'Address' }).getByRole('link', { name: address })).toBeVisible()
  await page.getByRole('button', { name: 'QR code' }).click()
  await expect(page.getByRole('img', { name: `QR code for ${address}` })).toBeVisible()
  await expect(page.getByText('Nobody has opened it yet')).toBeVisible()
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBeLessThanOrEqual(0)
  await shot(page, 'hosting-site', project)

  // Through the edge: the owner signs in on the main origin and lands on the app (here the mock upstream).
  await page.goto(address)
  await expect(page.getByRole('heading', { name: chosen, level: 1 })).toBeVisible()
  await expect(page.getByText('This is mock mode')).toBeVisible()

  // Paused, viewers see a paused page; resumed, the app again.
  await page.goBack()
  await expect(page.getByRole('heading', { name: chosen, level: 1 })).toBeVisible()
  await page.getByRole('button', { name: 'Pause' }).click()
  await expect(page.getByText('Paused by its owner.')).toBeVisible()
  await page.getByRole('button', { name: 'Resume' }).click()
  await expect(page.getByRole('button', { name: 'Pause' })).toBeVisible()

  // Alice, whom it is shared with, finds it under Shared with me.
  const ownPage = page.url()
  await page.getByRole('button', { name: 'Sign out' }).click()
  await signInAs(page, 'Microsoft', 'Alice Adams')
  await page.getByRole('link', { name: 'Shared with me' }).click()
  const shared = page.getByRole('list', { name: 'Sites shared with you' }).getByRole('listitem').filter({ hasText: chosen })
  await expect(shared).toContainText('From Wes Wong')
  await expect(shared.getByRole('link', { name: chosen })).toHaveAttribute('href', address)
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBeLessThanOrEqual(0)
  await shot(page, 'shared', project)
  await page.getByRole('button', { name: 'Sign out' }).click()
  await signInAs(page, 'Microsoft', 'Wes Wong')
  await expect(page.getByRole('heading', { name: 'Dashboard' })).toBeVisible()
  await page.goto(ownPage)

  // Revoked, it leaves the igloo's list and its name is held.
  await page.getByRole('button', { name: 'Revoke' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Revoke the site' }).click()
  await expect(page.getByText('No sites yet')).toBeVisible()
})

test('admins see every site and the held names', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.goto('/admin/hosting')
  await expect(page.getByRole('heading', { name: 'Hosting', level: 1 })).toBeVisible()
  await expect(page.getByRole('group', { name: 'Show' }).getByRole('button', { name: 'All' })).toHaveAttribute('aria-pressed', 'true')
  await page.getByRole('group', { name: 'Show' }).getByRole('button', { name: 'Down' }).click()
  await expect(page.getByText(/No sites match|Down/).first()).toBeVisible()
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBeLessThanOrEqual(0)
  await shot(page, 'hosting-admin', project)

  // Names: reserve one for everyone, then release it.
  await page.getByRole('link', { name: 'Names' }).click()
  const held = `held-${tag(project)}-${Date.now().toString(36)}`
  await page.getByRole('textbox', { name: 'Name' }).fill(held)
  await page.getByRole('textbox', { name: 'Reason' }).fill('Kept for the trading desk')
  await page.getByRole('button', { name: 'Reserve' }).click()
  const row = page.getByRole('list', { name: 'Held names' }).getByRole('listitem').filter({ hasText: held })
  await expect(row).toContainText('Reserved')
  await expect(page.getByText(/Always reserved: .*admin/)).toBeVisible()
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  await row.getByRole('button', { name: 'Release' }).click()
  await expect(row).toBeHidden()
})

test('a site nobody may see says nothing about whether it exists', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Dave Diaz')
  await page.goto('/sites/open?name=no-such-site')
  await expect(page).toHaveURL(/\/sites\/not-found$/)
  await expect(page.getByRole('heading', { name: 'This site isn’t available' })).toBeVisible()
  expect((await scan(page)).violations).toEqual([])
})

test('possible secrets in what was published stay listed after the page loads it again', async ({ page }) => {
  // Played back: the mock igloo has no folder to publish. The server's tests cover publishing.
  const id = '5b0c1a52-0000-4000-8000-0000000000c1'
  const site = {
    id, igloo_id: '5b0c1a52-0000-4000-8000-0000000000c2', owner_id: '5b0c1a52-0000-4000-8000-0000000000c3', name: 'desk-report', address: 'http://desk-report.apps.localhost:8787/',
    type: 'static_snapshot', folder: 'work/report', exposure: 'private', effective_exposure: 'private', audience: {}, keep_awake: false, wake_on_request: false, health_path: '/', pass_identity: false,
    allow_embed: false, csp_sources: [], state: 'live', state_reason: '', created_at: '2026-12-20T09:00:00Z', summary: 'Only you.',
  }
  let loads = 0
  await page.route(`**/api/sites/${id}`, (route) => {
    loads++
    return route.fulfill({ json: { site, viewers: [], hours: [], requests: [], versions: [], publish_level: 'on' } })
  })
  await page.route(`**/api/sites/${id}/publish`, (route) => route.fulfill({ json: { ...site, dlp_warnings: [{ file: 'index.html', line: 12, rule: 'AWS access key', masked: 'AKIA…' }] } }))
  await signInAs(page, 'Microsoft', 'Dave Diaz')
  await page.goto(`/sites/${id}`)
  await page.getByRole('button', { name: 'Publish' }).click()
  await expect.poll(() => loads).toBe(2)
  await settled(page)
  await expect(page.getByRole('status').filter({ hasText: '1 possible secret' })).toContainText('index.html line 12: AWS access key')
})
