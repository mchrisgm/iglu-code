import type { Page } from '@playwright/test'
import { expect, overflow, scan, settled, signInAs, test } from './helpers'

const shot = async (page: Page, name: string, project: string) => {
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/${name}-${project}.png`, fullPage: true })
}

const check = async (page: Page) => {
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
}

test('an admin invites someone before their first sign-in', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  // Invitations stay in the list once revoked, so each run invites someone new.
  const email = `joiner-${project}-${Date.now()}@firm.example`
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.goto('/admin/users')
  await page.getByRole('link', { name: 'Invitations' }).click()
  await expect(page.getByRole('heading', { name: 'Invitations', level: 1 })).toBeVisible()
  // Tess is in the seed: email only, not in the directory yet.
  const tess = page.getByRole('list', { name: 'Invitations' }).getByRole('listitem').filter({ hasText: 'tess@firm.example' })
  await expect(tess).toContainText('Not found yet')
  await expect(tess).toContainText('Starts')
  await check(page)
  await shot(page, 'pending-users', project)

  await page.getByRole('link', { name: 'Invite someone' }).click()
  await page.getByRole('textbox', { name: 'Email' }).fill('joiner')
  await page.getByRole('combobox', { name: 'What they will mostly do' }).selectOption('analyst')
  await page.getByRole('checkbox', { name: 'Analysts' }).check()
  await page.getByLabel('Access starts on').fill('2099-01-06')
  await page.getByRole('textbox', { name: 'Welcome note' }).fill('Welcome to Analysts. Your team works in JupyterLab.')
  // The server names the bad field; the form keeps everything.
  await page.getByRole('button', { name: 'Invite', exact: true }).click()
  await expect(page.getByText('Enter an email address')).toBeVisible()
  await page.getByRole('textbox', { name: 'Email' }).fill(email)
  await check(page)
  await shot(page, 'pending-user-form', project)
  await page.getByRole('button', { name: 'Invite', exact: true }).click()

  await expect(page.getByRole('heading', { name: email, level: 1 })).toBeVisible()
  await expect(page.getByText('Not found yet')).toBeVisible()
  await expect(page.locator('[data-tour="pending-facts"]')).toContainText('Analysts')
  await expect(page.getByRole('textbox', { name: 'Invite message' })).toHaveValue(new RegExp(`Microsoft account, ${email.replace(/\./g, '\\.')}`))
  await check(page)
  await shot(page, 'pending-user', project)

  await page.getByRole('button', { name: 'Revoke' }).click()
  await expect(page.getByText('Revoked. The person')).toBeVisible()
  await expect(page.getByText('Revoked', { exact: true })).toBeVisible()
})

test('a group owner invites someone into their group by email', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  const email = `owner-invite-${project}-${Date.now()}@firm.example`
  // Jane owns Analysts.
  await signInAs(page, 'Microsoft', 'Jane Jones')
  await page.goto('/admin/groups')
  await page.getByRole('link', { name: 'Analysts' }).first().click()
  await expect(page.getByRole('heading', { name: 'Analysts', level: 1 })).toBeVisible()
  await page.getByRole('button', { name: 'Invite by email' }).click()
  const dialog = page.getByRole('dialog', { name: 'Invite someone to Analysts' })
  await dialog.getByRole('textbox', { name: 'Email' }).fill('carol@firm.example')
  await dialog.getByRole('button', { name: 'Invite' }).click()
  // Someone already in Iglu is added as a member instead.
  await expect(dialog.getByText('already uses Iglu', { exact: false })).toBeVisible()
  await dialog.getByRole('textbox', { name: 'Email' }).fill(email)
  await dialog.getByRole('button', { name: 'Invite' }).click()
  await expect(page.getByText(`Invited ${email}`)).toBeVisible()
  const row = page.getByRole('list', { name: 'Members' }).getByRole('listitem').filter({ hasText: email })
  await expect(row).toContainText('Not signed in yet')
  await check(page)
  await shot(page, 'group-pending-member', project)
})

test('someone who signs in before their start date sees when it starts', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  // The picker's people have all signed in before, so the answer is shaped here.
  await page.route('**/api/me', async (route) => {
    const response = await route.fetch()
    const me = await response.json()
    await route.fulfill({ response, json: { ...me, access_starts_on: '2099-01-06', welcome_note: 'Welcome to Analysts, Sam. Your team works in JupyterLab.' } })
  })
  await signInAs(page, 'Microsoft', 'Dave Diaz')
  const notice = page.locator('[data-tour="access-starts"]')
  await expect(notice.getByRole('heading', { name: /Your Iglu access starts on/ })).toBeVisible()
  await expect(notice).toContainText('Welcome to Analysts, Sam.')
  await check(page)
  await shot(page, 'access-starts', project)
})
