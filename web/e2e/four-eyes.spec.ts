import type { Page } from '@playwright/test'
import { expect, overflow, scan, settled, signInAs, test } from './helpers'

test.describe.configure({ mode: 'serial' })

const shot = async (page: Page, name: string) => {
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/${name}-desktop.png`, fullPage: true })
}

/** Sets change approval through the API as the signed-in admin, with a reason in case it needs one; returns the status. */
const setFourEyes = (page: Page, on: boolean) =>
  page.evaluate(async (on) => {
    const res = await fetch('/api/admin/settings', {
      method: 'PATCH',
      headers: { 'Content-Type': 'application/json', 'Iglu-Change-Reason': encodeURIComponent('Browser tests') },
      body: JSON.stringify({ changes: [{ key: 'admins.require_four_eyes', value: on }] }),
    })
    return { status: res.status, id: ((await res.json().catch(() => ({}))) as { change_request?: { id: string } }).change_request?.id }
  }, on)

const approve = (page: Page, id: string) =>
  page.evaluate(
    (id) => fetch(`/api/admin/change-requests/${id}/approve`, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: '{}' }).then((r) => r.status),
    id,
  )

const set = 'Four eyes docs'

test.beforeAll(async ({ browser }) => {
  // Two approvers must have signed in, or Iglu is in bootstrap mode and nothing waits.
  const page = await browser.newPage()
  await signInAs(page, 'Microsoft', 'Fiona Fox')
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await expect(page.getByRole('button', { name: 'Sign out' })).toBeVisible()
  // An earlier run that stopped half way may have left the set; with approval still off it goes at once.
  await page.evaluate(() => fetch('/api/admin/egress-sets/four-eyes-docs', { method: 'DELETE' }))
  expect((await setFourEyes(page, true)).status).toBe(200)
  await page.close()
})

test.afterAll(async ({ browser }) => {
  // Back to how the rest of the suite expects it: turning approval off needs a second person.
  const page = await browser.newPage()
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await expect(page.getByRole('button', { name: 'Sign out' })).toBeVisible()
  const off = await setFourEyes(page, false)
  if (off.status === 202 && off.id) {
    await signInAs(page, 'Microsoft', 'Fiona Fox')
    await expect(page.getByRole('button', { name: 'Sign out' })).toBeVisible()
    expect(await approve(page, off.id)).toBe(200)
  }
  await page.close()
})

test('a change waits for a reason and a second person', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Frank Foster')
  await page.goto('/admin/egress-sets/new')
  await page.getByRole('textbox', { name: 'Name' }).fill(set)
  await page.getByRole('textbox', { name: 'Domains' }).fill('docs.example.org')
  await page.getByRole('button', { name: 'Create egress set' }).click()

  // The server wants a reason; the editor needs no code of its own for it.
  const ask = page.getByRole('dialog', { name: 'Why this change?' })
  await expect(ask).toBeVisible()
  await expect(ask.getByRole('checkbox', { name: 'Emergency, apply now' })).toHaveCount(0) // Frank is no admin
  await ask.getByRole('textbox', { name: 'Reason' }).fill('Docs for the platform team')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  await shot(page, 'change-reason')
  await ask.getByRole('button', { name: 'Send for approval' }).click()

  // Sent, not applied: the request opens.
  await expect(page.getByRole('heading', { name: 'Create an egress set', level: 1 })).toBeVisible()
  await expect(page.getByText('Sent for approval. It applies when a second approver approves it.')).toBeVisible()
  await expect(page.getByText('Waiting for approval')).toBeVisible()
  await expect(page.getByRole('button', { name: 'Withdraw' })).toBeVisible()
  await expect(page.getByRole('button', { name: 'Approve' })).toHaveCount(0)
  const request = page.url()

  // Fiona approves it from her queue.
  await signInAs(page, 'Microsoft', 'Fiona Fox')
  await page.goto('/admin/changes')
  await page
    .getByRole('list', { name: 'Change requests' })
    .getByRole('listitem')
    .filter({ hasText: 'Docs for the platform team' })
    .getByRole('link', { name: 'Create an egress set' })
    .click()
  expect(page.url()).toBe(request)
  await page.getByRole('button', { name: 'Approve' }).click()
  await page.getByRole('dialog', { name: 'Approve this change' }).getByRole('button', { name: 'Approve and apply' }).click()
  await expect(page.getByText('Approved. The change applied.')).toBeVisible()
  await expect(page.locator('.badge').filter({ hasText: 'Applied' })).toBeVisible()
  await page.goto('/admin/egress-sets')
  await expect(page.getByRole('list', { name: 'Egress sets' }).getByRole('link', { name: set })).toBeVisible()
})

test('an admin applies an emergency change, and another reviews it', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.goto('/admin/egress-sets')
  await page.getByRole('list', { name: 'Egress sets' }).getByRole('link', { name: set }).click()
  await page.getByRole('button', { name: 'Delete' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Delete egress set' }).click()
  const ask = page.getByRole('dialog', { name: 'Why this change?' })
  await ask.getByRole('textbox', { name: 'Reason' }).fill('Leaked domain list')
  await ask.getByRole('checkbox', { name: 'Emergency, apply now' }).check()
  await ask.getByRole('button', { name: 'Apply now' }).click()
  await expect(page.getByRole('heading', { name: 'Egress sets', level: 1 })).toBeVisible()
  await expect(page.getByRole('main')).not.toContainText(set)

  await signInAs(page, 'Microsoft', 'Fiona Fox')
  await page.goto('/admin/changes?queue=review')
  const row = page.getByRole('list', { name: 'Change requests' }).getByRole('listitem').filter({ hasText: 'Leaked domain list' })
  await expect(row).toContainText('Emergency change')
  await row.getByRole('link', { name: 'Delete an egress set' }).click()
  await page.getByRole('button', { name: 'Review' }).click()
  await page.getByRole('dialog', { name: 'Review this change' }).getByRole('button', { name: 'Mark reviewed' }).click()
  await expect(page.getByText(/^Reviewed\./)).toBeVisible()
})

test('settings sent for approval are not unsaved changes', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.goto('/admin/settings/admins_roles')
  await page.getByRole('button', { name: 'Change Minimum number of admins' }).click()
  const edit = page.getByRole('dialog', { name: 'Minimum number of admins' })
  await edit.getByRole('textbox', { name: 'Minimum number of admins' }).fill('3')
  await edit.getByRole('button', { name: 'Add to changes' }).click()
  const unsaved = page.getByRole('region', { name: 'Unsaved changes' })
  // Another settings page keeps the change; any other page would lose it.
  await page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Projects' }).click()
  const leave = page.getByRole('dialog', { name: 'Leave without saving?' })
  await leave.getByRole('button', { name: 'Stay here' }).click()
  await unsaved.getByRole('button', { name: 'Review changes' }).click()
  await page.getByRole('dialog', { name: /^Review / }).getByRole('button', { name: 'Save 1 change' }).click()
  const ask = page.getByRole('dialog', { name: 'Why this change?' })
  await ask.getByRole('textbox', { name: 'Reason' }).fill('More than two admins')
  await ask.getByRole('button', { name: 'Send for approval' }).click()
  // The request opens at once, with nothing asked about leaving.
  await expect(page.getByText('Sent for approval. It applies when a second approver approves it.')).toBeVisible()
  await expect(leave).toHaveCount(0)
  await page.getByRole('button', { name: 'Withdraw' }).click()
  await page.getByRole('dialog', { name: 'Withdraw this change' }).getByRole('button', { name: 'Withdraw' }).click()
  await expect(page.getByText('Withdrawn. Nothing changed.')).toBeVisible()
})

test('cancelling the reason saves nothing', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Frank Foster')
  await page.goto('/admin/egress-sets/new')
  await page.getByRole('textbox', { name: 'Name' }).fill('Never saved')
  await page.getByRole('textbox', { name: 'Domains' }).fill('never.example.org')
  await page.getByRole('button', { name: 'Create egress set' }).click()
  await page.getByRole('dialog', { name: 'Why this change?' }).getByRole('button', { name: 'Cancel' }).click()
  // The editor shows the server's refusal and keeps the draft.
  await expect(page.getByRole('textbox', { name: 'Name' })).toHaveValue('Never saved')
})

test('an import shows its approver every value it sets', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.goto('/admin/settings/config_export_import')
  const git = page.getByRole('region', { name: 'Configuration as code' })
  // The mock's colleague edited one group in the repository (spec §30).
  await git.getByRole('button', { name: 'Propose from git' }).click()
  await git.getByRole('checkbox', { name: 'I know where this bundle came from and trust it' }).check()
  await git.getByRole('button', { name: 'Propose the import' }).click()
  const ask = page.getByRole('dialog', { name: 'Why this change?' })
  await ask.getByRole('textbox', { name: 'Reason' }).fill('As edited in the repository')
  await ask.getByRole('button', { name: 'Send for approval' }).click()
  await expect(page.getByRole('heading', { name: 'Import configuration', level: 1 })).toBeVisible()
  const request = page.url()

  await signInAs(page, 'Microsoft', 'Fiona Fox')
  await page.goto(request)
  const object = page.getByRole('list', { name: 'What changes' }).getByRole('listitem')
  await expect(object).toHaveCount(1)
  await expect(object).toContainText('Research')
  await expect(object).toContainText('Change')
  await expect(object).toContainText('groups/research')
  await expect(object.getByRole('definition').first()).toBeVisible() // the value now, and the one it gets
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  await page.setViewportSize({ width: 360, height: 740 })
  expect(await overflow(page)).toBe(0)
  await page.setViewportSize({ width: 1280, height: 800 })
  await shot(page, 'change-import')

  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.goto(request)
  await page.getByRole('button', { name: 'Withdraw' }).click()
  await page.getByRole('dialog', { name: 'Withdraw this change' }).getByRole('button', { name: 'Withdraw' }).click()
  await expect(page.getByText('Withdrawn. Nothing changed.')).toBeVisible()
})
