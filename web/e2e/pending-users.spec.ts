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
  await page.getByRole('checkbox', { name: 'Analysts', exact: true }).check()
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
  await page.getByRole('textbox', { name: 'Onboarding ticket' }).fill('RITM0010042')
  await page.getByRole('button', { name: 'Add to ticket' }).click()
  await expect(page.getByText('Added to RITM0010042 in ServiceNow.')).toBeVisible()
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

test('an admin imports invitations from a CSV file after checking them', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  const stamp = `${project}-${Date.now()}`
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.goto('/admin/users/pending')
  await page.getByRole('button', { name: 'Import CSV' }).click()
  const dialog = page.getByRole('dialog', { name: 'Import invitations' })
  const csv = dialog.getByRole('textbox', { name: 'CSV' })
  await csv.fill(`email,groups,active_from\ncsv-a-${stamp}@firm.example,Analysts,2099-01-06\ncsv-b-${stamp}@firm.example,Nobody,\n`)
  await dialog.getByRole('button', { name: 'Check' }).click()
  await expect(dialog.getByRole('status')).toContainText('1 of 2 rows need fixing')
  await expect(dialog.getByRole('list', { name: 'Rows' })).toContainText('There is no group called Nobody.')
  await expect(dialog.getByRole('button', { name: 'Invite 2 people' })).toBeDisabled()
  await check(page)
  await shot(page, 'pending-import', project)
  await csv.fill(`email,groups,active_from\ncsv-a-${stamp}@firm.example,Analysts,2099-01-06\ncsv-b-${stamp}@firm.example,,\n`)
  await dialog.getByRole('button', { name: 'Check' }).click()
  await expect(dialog.getByRole('status')).toContainText('All 2 can be invited')
  await dialog.getByRole('button', { name: 'Invite 2 people' }).click()
  await expect(dialog.getByRole('status')).toHaveText('Invited 2 people.')
  await expect(dialog.getByRole('list', { name: 'Rows' })).toContainText('Not found yet')
  await dialog.getByRole('button', { name: 'Done' }).click()
  await expect(page.getByText('Invited 2 people.')).toBeVisible()
  await expect(page.getByRole('list', { name: 'Invitations' })).toContainText(`csv-b-${stamp}@firm.example`)
})

test('an admin previews an invited person’s first day and sets a group’s', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  await signInAs(page, 'Microsoft', 'Carol Clark')
  // Tess was invited 64 days ago; Sam, into Analysts, may have signed in since.
  await page.goto('/admin/users/pending')
  const invitations = page.getByRole('list', { name: 'Invitations' }).getByRole('listitem')
  await expect(invitations.filter({ hasText: 'tess@firm.example' })).toContainText('Not signed in after 60 days')
  await invitations.filter({ hasText: 'sam@firm.example' }).getByRole('link', { name: 'sam@firm.example' }).click()
  await page.getByRole('button', { name: 'Preview first day' }).click()
  const preview = page.locator('[data-tour="first-day-preview"]')
  await expect(preview).toContainText('Analyse data, from their invitation')
  await expect(preview).toContainText('Required by one of their groups')
  await expect(page.getByText('Welcome to Analysts. We work in JupyterLab')).toBeVisible()
  await expect(page.getByRole('heading', { name: 'Tutorial path' })).toBeVisible()
  await expect(page.getByText('Pinned by Analysts').first()).toBeVisible()
  await check(page)
  await shot(page, 'pending-first-day', project)

  await page.goto('/admin/groups')
  await page.getByRole('link', { name: 'Analysts' }).first().click()
  const firstDay = page.locator('[data-tour="group-onboarding"]')
  await expect(firstDay).toContainText('handling-firm-data, first-igloo')
  await page.getByRole('button', { name: 'Edit first day' }).click()
  await expect(page.getByRole('dialog', { name: 'First day in Analysts' })).toBeVisible()
  await expect(page.getByRole('combobox', { name: 'Persona' })).toHaveValue('analyst')
  await check(page)
  await shot(page, 'group-first-day', project)
  // One project saves: both at once would race on the group's version.
  await page.getByRole('button', { name: project === 'desktop' ? 'Save' : 'Cancel' }).click()
  await expect(page.getByRole('dialog')).toBeHidden()
  await expect(firstDay).toContainText('Required')
})
