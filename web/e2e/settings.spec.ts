import type { Page } from '@playwright/test'
import { ensureGroup, expect, overflow, scan, settled, signInAs, test } from './helpers'

// The categories are a list of links beside the settings, and one choice above them on a phone.
async function pick(page: Page, project: string, category: string) {
  if (project === 'phone-360') await page.getByRole('combobox', { name: 'Category' }).selectOption({ label: category })
  else await page.getByRole('navigation', { name: 'Setting categories' }).getByRole('link', { name: category }).click()
  await expect(page.getByRole('heading', { name: category, level: 2 })).toBeVisible()
}

test('an auditor browses, searches and filters the settings', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  await signInAs(page, 'Microsoft', 'Erin Evans')
  await page.getByRole('link', { name: 'Admin', exact: true }).click()
  await page.getByRole('navigation', { name: 'Admin' }).getByRole('link', { name: 'Settings' }).click()
  await expect(page.getByRole('heading', { name: 'Settings', level: 1 })).toBeVisible()

  // It opens on the first category that has settings, and the address says which.
  await expect(page).toHaveURL(/\/admin\/settings\/general$/)
  await expect(page.getByRole('heading', { name: 'General', level: 2 })).toBeVisible()
  await pick(page, project, 'Identity & sessions')
  const list = page.getByRole('list', { name: 'Settings' })
  const environment = page.getByRole('list', { name: 'Environment values' })
  const providers = list.getByRole('listitem').filter({ hasText: 'Sign-in providers' })
  await expect(providers).toContainText('identity.login_providers')
  await expect(providers).toContainText('microsoft, github')
  await expect(providers).toContainText('Two-person approval')
  await expect(list.getByRole('listitem').filter({ hasText: 'GitHub organisations' })).toContainText('None')
  // Reading is all an auditor may do here.
  await expect(page.getByRole('button', { name: /^Change / })).toHaveCount(0)
  // One way to change category at a time: the list of links, or on a phone the single choice.
  const nav = page.getByRole('navigation', { name: 'Setting categories' })
  if (project === 'desktop') {
    await expect(nav.getByRole('link')).toHaveCount(27)
    await expect(nav.getByRole('link', { name: 'Identity & sessions' })).toHaveAttribute('aria-current', 'page')
    await expect(page.getByRole('combobox', { name: 'Category' })).toHaveCount(0)
  } else {
    await expect(nav).toHaveCount(0)
    await expect(page.getByRole('combobox', { name: 'Category' })).toHaveValue('identity_sessions')
  }
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  if (process.env.IGLU_SCREENSHOTS === '1') {
    await page.screenshot({ path: `../docs/screenshots/settings-${project}.png`, fullPage: true })
  }

  await pick(page, project, 'Admins & roles')
  await expect(page).toHaveURL(/\/admin\/settings\/admins_roles$/)
  await expect(list.getByRole('listitem').filter({ hasText: 'Minimum number of admins' })).toContainText('admins.min_admins')
  await expect(providers).toHaveCount(0)
  await expect(environment).toHaveCount(0)

  // Most categories fill up as the features they control are built.
  await pick(page, project, 'Audit & retention')
  await expect(page.getByText('No settings in Audit & retention yet')).toBeVisible()

  // A search looks in every category and says where each setting lives.
  await page.getByRole('searchbox', { name: 'Search settings' }).fill('PROXIES')
  await expect(page.getByRole('heading', { name: 'Settings matching “PROXIES”', level: 2 })).toBeVisible()
  await expect(list.getByRole('listitem')).toHaveCount(1)
  await expect(list.getByRole('listitem')).toContainText('Trusted reverse proxies')
  await expect(list.getByRole('listitem')).toContainText('System')
  await page.getByRole('searchbox', { name: 'Search settings' }).fill('no such setting anywhere')
  await expect(page.getByText('No settings match “no such setting anywhere”')).toBeVisible()
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  await page.getByRole('button', { name: 'Clear search' }).click()
  await expect(page.getByRole('heading', { name: 'Audit & retention', level: 2 })).toBeVisible()

  // The filters narrow what is listed.
  await pick(page, project, 'System')
  await expect(list.getByRole('listitem')).toHaveCount(5)

  // What Iglu takes from its environment is listed there too: read-only, and without the values.
  await expect(environment.getByRole('listitem').filter({ hasText: 'IGLU_DATABASE_URL' })).toContainText('Database connection')
  const mock = environment.getByRole('listitem').filter({ hasText: 'IGLU_MOCK' })
  await expect(mock).toContainText('Mock mode')
  await expect(mock).toContainText('Set in environment')
  await expect(mock).toContainText('Hidden')
  const roleMap = environment.getByRole('listitem').filter({ hasText: 'ROLE_MAP' })
  await expect(roleMap).toContainText('Not set')
  await expect(roleMap).not.toContainText('Set in environment')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  if (process.env.IGLU_SCREENSHOTS === '1') {
    await page.screenshot({ path: `../docs/screenshots/settings-system-${project}.png`, fullPage: true })
  }
  await page.getByRole('searchbox', { name: 'Search settings' }).fill('migrations')
  await expect(list.getByRole('listitem')).toHaveCount(1)
  await expect(environment).toHaveCount(0)
  await page.getByRole('searchbox', { name: 'Search settings' }).fill('')
  await expect(environment).toBeVisible()
  await page.getByRole('checkbox', { name: 'Only two-person approval' }).check()
  await expect(list.getByRole('listitem')).toHaveCount(2)
  await expect(environment).toHaveCount(0)
  await expect(list.getByRole('listitem').filter({ hasText: 'Trusted reverse proxies' })).toHaveCount(1)
  await expect(list.getByRole('listitem').filter({ hasText: 'Static copy' })).toHaveCount(1)
  await page.getByRole('checkbox', { name: 'Only two-person approval' }).uncheck()
  await expect(list.getByRole('listitem')).toHaveCount(5)
  expect(await overflow(page)).toBe(0)
})

test('someone who may not see the platform has no Settings link, and the page says why', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Dave Diaz')
  await expect(page.getByRole('heading', { name: 'Dashboard' })).toBeVisible()
  await expect(page.getByRole('link', { name: 'Admin', exact: true })).toHaveCount(0)
  await page.goto('/admin/settings')
  await expect(page.getByText('You don’t have access to the settings')).toBeVisible()
})

// Both projects share one database, so each changes a setting the other, and every other test, leaves alone.
const mine: Record<string, string> = { desktop: 'Microsoft tenant ID', 'phone-360': 'Microsoft application (client) ID' }
const made: Record<string, string> = { desktop: '11111111-1111-4111-8111-111111111111', 'phone-360': '22222222-2222-4222-8222-222222222222' }

test('an admin changes a setting, reviews it, saves it and resets it', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  const label = mine[project]
  const value = made[project]
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.goto('/admin/settings/identity_sessions')
  const list = page.getByRole('list', { name: 'Settings' })
  const row = list.getByRole('listitem').filter({ hasText: label })
  const edit = page.getByRole('dialog', { name: label })
  const unsaved = page.getByRole('region', { name: 'Unsaved changes' })
  const save = async (n: string) => {
    await unsaved.getByRole('button', { name: 'Review changes' }).click()
    await page.getByRole('dialog', { name: /^Review / }).getByRole('button', { name: `Save ${n}` }).click()
  }
  await expect(row).toBeVisible()
  // An earlier run that stopped half way may have left the value changed.
  if (await row.getByText('Changed', { exact: true }).isVisible()) {
    await row.getByRole('button', { name: `Change ${label}` }).click()
    await edit.getByRole('button', { name: 'Reset to default' }).click()
    await save('1 change')
    await expect(row.getByText('Changed', { exact: true })).toHaveCount(0)
  }

  // A number is checked as it is entered, and entering the value in force leaves nothing to save.
  await pick(page, project, 'Admins & roles')
  await page.getByRole('button', { name: 'Change Minimum number of admins' }).click()
  const admins = page.getByRole('dialog', { name: 'Minimum number of admins' })
  const box = admins.getByRole('textbox', { name: 'Minimum number of admins' })
  const inForce = await box.inputValue()
  await expect(admins).toContainText('A whole number from 1 to 20.')
  await box.fill('0')
  await admins.getByRole('button', { name: 'Add to changes' }).click()
  await expect(admins).toContainText('Enter a whole number from 1 to 20.')
  await expect(box).toHaveAttribute('aria-invalid', 'true')
  await box.fill(inForce)
  await admins.getByRole('button', { name: 'Add to changes' }).click()
  await expect(admins).toHaveCount(0)
  await expect(unsaved).toHaveCount(0)

  // What the server refuses is explained, and nothing is changed.
  await page.getByRole('button', { name: 'Change Admin account rule' }).click()
  const rule = page.getByRole('dialog', { name: 'Admin account rule' })
  await rule.getByRole('textbox', { name: 'Admin account rule' }).fill('^nobody$')
  await rule.getByRole('button', { name: 'Add to changes' }).click()
  await expect(unsaved).toContainText('1 unsaved change')
  const ruleRow = list.getByRole('listitem').filter({ has: page.getByText('Admin account rule', { exact: true }) })
  await expect(ruleRow).toContainText('^nobody$')
  await expect(ruleRow).toContainText('Not saved')
  await unsaved.getByRole('button', { name: 'Review changes' }).click()
  const review = page.getByRole('dialog', { name: 'Review 1 change' })
  await expect(review).toContainText('Admin account rule')
  await expect(review).toContainText('^nobody$')
  await review.getByRole('button', { name: 'Save 1 change' }).click()
  await expect(review.getByRole('alert')).toContainText('does not match your own account, carol@firm.example')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  if (process.env.IGLU_SCREENSHOTS === '1') {
    await page.screenshot({ path: `../docs/screenshots/settings-review-${project}.png` })
  }
  await review.getByRole('button', { name: 'Keep editing' }).click()
  await unsaved.getByRole('button', { name: 'Discard' }).click()
  await expect(unsaved).toHaveCount(0)
  await expect(ruleRow).not.toContainText('^nobody$')

  // A change that is saved shows at once, with who made it.
  await pick(page, project, 'Identity & sessions')
  await row.getByRole('button', { name: `Change ${label}` }).click()
  await expect(edit.getByRole('button', { name: 'Reset to default' })).toHaveCount(0)
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  if (process.env.IGLU_SCREENSHOTS === '1') {
    await page.screenshot({ path: `../docs/screenshots/settings-change-${project}.png` })
  }
  // The server judges formats; its reason is shown beside the change it refused.
  await edit.getByRole('textbox', { name: label }).fill('not an id')
  await edit.getByRole('button', { name: 'Add to changes' }).click()
  await unsaved.getByRole('button', { name: 'Review changes' }).click()
  await page.getByRole('dialog', { name: 'Review 1 change' }).getByRole('button', { name: 'Save 1 change' }).click()
  await expect(page.getByRole('dialog', { name: 'Review 1 change' }).getByRole('listitem')).toContainText('This value was refused: must match')
  await expect(page.getByRole('dialog', { name: 'Review 1 change' }).getByRole('alert')).toHaveText('Some of these changes cannot be made. Nothing was changed.')
  await page.getByRole('dialog', { name: 'Review 1 change' }).getByRole('button', { name: 'Keep editing' }).click()
  await row.getByRole('button', { name: `Undo the change to ${label}` }).click()
  await row.getByRole('button', { name: `Change ${label}` }).click()
  await edit.getByRole('textbox', { name: label }).fill(`  ${value}  `)
  await edit.getByRole('button', { name: 'Add to changes' }).click()
  await expect(row).toContainText(value)
  // A change that is not saved yet can be changed again.
  await row.getByRole('button', { name: `Change ${label}` }).click()
  await expect(edit.getByRole('textbox', { name: label })).toHaveValue(value)
  await edit.getByRole('button', { name: 'Cancel' }).click()
  await expect(row).toContainText('Not saved')
  await settled(page)
  expect(await overflow(page)).toBe(0)
  if (process.env.IGLU_SCREENSHOTS === '1') {
    await page.screenshot({ path: `../docs/screenshots/settings-unsaved-${project}.png`, fullPage: true })
  }
  await row.getByRole('button', { name: `Undo the change to ${label}` }).click()
  await expect(unsaved).toHaveCount(0)
  await row.getByRole('button', { name: `Change ${label}` }).click()
  await edit.getByRole('textbox', { name: label }).fill(value)
  await edit.getByRole('button', { name: 'Add to changes' }).click()
  await save('1 change')
  await expect(page.getByRole('status').filter({ hasText: 'changed' })).toHaveText('1 setting changed. It is in force now.')
  await expect(unsaved).toHaveCount(0)
  await expect(row.getByText('Changed', { exact: true })).toBeVisible()
  await expect(row).toContainText(value)
  await expect(row).toContainText('Not set')
  await expect(row).toContainText('Changed by Carol Clark')
  await expect(row).not.toContainText('Not saved')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)

  // Back to the default, which the review names.
  await row.getByRole('button', { name: `Change ${label}` }).click()
  await edit.getByRole('button', { name: 'Reset to default' }).click()
  await expect(row).toContainText('Not saved')
  await unsaved.getByRole('button', { name: 'Review changes' }).click()
  await expect(page.getByRole('dialog', { name: 'Review 1 change' })).toContainText('Not set (the default)')
  await expect(page.getByRole('dialog', { name: 'Review 1 change' })).toContainText(value)
  await page.getByRole('dialog', { name: 'Review 1 change' }).getByRole('button', { name: 'Save 1 change' }).click()
  await expect(row.getByText('Changed', { exact: true })).toHaveCount(0)
  await expect(row).not.toContainText(value)
})

test('an old sign-in is renewed and the unsaved changes come back', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.goto('/admin/settings/admins_roles')
  await page.getByRole('button', { name: 'Change Admin account rule' }).click()
  const rule = page.getByRole('dialog', { name: 'Admin account rule' })
  // Never saved: the server would refuse this rule, and the test discards it.
  await rule.getByRole('textbox', { name: 'Admin account rule' }).fill('^nobody$')
  await rule.getByRole('button', { name: 'Add to changes' }).click()
  const unsaved = page.getByRole('region', { name: 'Unsaved changes' })

  // The mock always signs in fresh, so the server's refusal of an old sign-in is played once.
  await page.route('**/api/admin/settings', (route) =>
    route.request().method() === 'PATCH'
      ? route.fulfill({ status: 403, json: { error: 'step_up_required', message: "Sign in again to confirm it's you, then try again.", details: { sign_in: '/auth/login/microsoft?fresh=true' } } })
      : route.fallback(),
  )
  await unsaved.getByRole('button', { name: 'Review changes' }).click()
  await page.getByRole('dialog', { name: 'Review 1 change' }).getByRole('button', { name: 'Save 1 change' }).click()
  const dialog = page.getByRole('dialog', { name: 'Sign in again to continue' })
  await expect(dialog).toContainText('Your changes are kept')
  await page.unroute('**/api/admin/settings')

  await dialog.getByRole('link', { name: 'Sign in again' }).click()
  await page.getByRole('link', { name: 'Carol Clark' }).click()
  await expect(page).toHaveURL(/\/admin\/settings\/admins_roles$/)
  await expect(page.getByRole('status').filter({ hasText: 'signed in again' })).toContainText('Your changes are back')
  await expect(unsaved).toContainText('1 unsaved change')
  await expect(page.getByRole('list', { name: 'Settings' })).toContainText('^nobody$')
  await unsaved.getByRole('button', { name: 'Discard' }).click()
  await expect(unsaved).toHaveCount(0)
})

test('an object setting is shown in words and edited part by part', async ({ page }, testInfo) => {
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.goto('/admin/settings/cluster_backup_dr')
  const row = page.getByRole('list', { name: 'Settings' }).getByRole('listitem').filter({ hasText: 'Backups kept' })
  await expect(row).toContainText('None')
  await row.getByRole('button', { name: 'Change Backups kept' }).click()
  const edit = page.getByRole('dialog', { name: 'Backups kept' })
  await edit.getByRole('button', { name: 'Set Daily backups' }).click()
  const daily = edit.getByRole('textbox', { name: 'Daily backups' })
  await expect(daily).toBeFocused()
  await edit.getByRole('button', { name: 'Add to changes' }).click()
  await expect(edit).toContainText('Enter a whole number of at least 0.')
  await daily.fill('7')
  await edit.getByRole('button', { name: 'Set Weekly backups' }).click()
  await edit.getByRole('textbox', { name: 'Weekly backups' }).fill('4')
  await edit.getByRole('button', { name: 'Set Monthly backups' }).click()
  await edit.getByRole('button', { name: 'Clear Monthly backups' }).click()
  await expect(edit.getByRole('button', { name: 'Set Monthly backups' })).toBeFocused()
  expect((await scan(page)).violations).toEqual([])
  if (process.env.IGLU_SCREENSHOTS) await page.screenshot({ path: `../docs/screenshots/setting-parts-${testInfo.project.name}.png` })
  await edit.getByRole('button', { name: 'Add to changes' }).click()
  await expect(edit).toHaveCount(0)
  const unsaved = page.getByRole('region', { name: 'Unsaved changes' })
  await unsaved.getByRole('button', { name: 'Review changes' }).click()
  const review = page.getByRole('dialog', { name: /^Review / })
  await expect(review).toContainText('keep daily 7, keep weekly 4')
  await review.getByRole('button', { name: 'Keep editing' }).click()
  await unsaved.getByRole('button', { name: 'Discard' }).click()
  await expect(unsaved).toHaveCount(0)
})

test('a list of objects is filled in entry by entry', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.goto('/admin/settings/privacy_records')
  await page.getByRole('button', { name: 'Change Where data is stored' }).click()
  const edit = page.getByRole('dialog', { name: 'Where data is stored' })
  const n = await edit.getByRole('button', { name: /^Remove Location/ }).count() // the demo lists some
  await edit.getByRole('button', { name: 'Add location' }).click()
  const added = edit.getByRole('group', { name: `Location ${n + 1}` })
  await expect(added.getByRole('textbox', { name: 'Store' })).toBeFocused()
  await added.getByRole('textbox', { name: 'Store' }).fill('Tape library')
  await edit.getByRole('button', { name: 'Add to changes' }).click()
  await expect(added).toContainText('Fill this in.')
  await added.getByRole('textbox', { name: 'Location' }).fill('London, primary')
  await edit.getByRole('button', { name: 'Add location' }).click()
  await edit.getByRole('button', { name: `Remove Location ${n + 2}` }).click()
  await edit.getByRole('button', { name: 'Add to changes' }).click()
  const unsaved = page.getByRole('region', { name: 'Unsaved changes' })
  await unsaved.getByRole('button', { name: 'Review changes' }).click()
  await expect(page.getByRole('dialog', { name: /^Review / })).toContainText('store Tape library, location London, primary')
})

test('download approval is set by picking approvers and patterns, not by typing JSON', async ({ page }, testInfo) => {
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.goto('/admin/settings/files_downloads')
  await page.getByRole('button', { name: 'Change Download approval' }).click()
  const edit = page.getByRole('dialog', { name: 'Download approval' })
  const approvers = edit.getByRole('list', { name: 'Approvers' })
  await expect(approvers).toContainText('The owners of the person’s groups')
  await edit.getByRole('combobox', { name: 'Add an approver' }).selectOption('role:privacy_officer')
  await edit.getByRole('combobox', { name: 'Add an approver' }).selectOption('person')
  await edit.getByRole('searchbox', { name: 'Find a person' }).fill('Carol')
  await edit.getByRole('combobox', { name: 'Person to add' }).selectOption({ label: 'Carol Clark (carol@firm.example)' })
  await approvers.getByRole('button', { name: 'Remove The owners of the person’s groups' }).click()
  await expect(approvers.getByRole('listitem')).toHaveText([/Everyone with the role privacy officer/, /carol@firm\.example/])
  expect((await scan(page)).violations).toEqual([])
  if (process.env.IGLU_SCREENSHOTS) await page.screenshot({ path: `../docs/screenshots/setting-approvers-${testInfo.project.name}.png` })
  await edit.getByRole('button', { name: 'Add to changes' }).click()
  const unsaved = page.getByRole('region', { name: 'Unsaved changes' })
  await unsaved.getByRole('button', { name: 'Review changes' }).click()
  const review = page.getByRole('dialog', { name: /^Review / })
  await expect(review).toContainText('approvers role:privacy_officer, user:carol@firm.example')
  await review.getByRole('button', { name: 'Keep editing' }).click()
  await unsaved.getByRole('button', { name: 'Discard' }).click()
})

const capped: Record<string, string> = { desktop: 'Igloos per person', 'phone-360': 'Running igloos per person' }

test('an admin sets a ceiling no policy can pass, then removes it', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  const label = capped[project]
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.goto('/admin/settings/igloos_resources')
  const row = page.getByRole('list', { name: 'Settings' }).getByRole('listitem').filter({ has: page.getByText(label, { exact: true }) })
  const edit = page.getByRole('dialog', { name: `${label}: ceiling` })
  const unsaved = page.getByRole('region', { name: 'Unsaved changes' })
  const review = page.getByRole('dialog', { name: 'Review 1 change' })
  const ceilingButton = row.getByRole('button', { name: `Change the ceiling of ${label}` })
  await expect(row).toBeVisible()
  // An earlier run that stopped half way may have left a ceiling.
  if ((await ceilingButton.textContent()) === 'Change ceiling') {
    await ceilingButton.click()
    await edit.getByRole('button', { name: 'Remove ceiling' }).click()
    await unsaved.getByRole('button', { name: 'Review changes' }).click()
    await review.getByRole('button', { name: 'Save 1 change' }).click()
  }
  await expect(row).toContainText('CeilingNo ceiling')
  await expect(ceilingButton).toHaveText('Set ceiling')

  await ceilingButton.click()
  await expect(edit).toContainText('The most any policy can give for this setting.')
  await expect(edit.getByRole('button', { name: 'Remove ceiling' })).toHaveCount(0)
  await edit.getByRole('textbox', { name: label }).fill('-1')
  await edit.getByRole('button', { name: 'Add to changes' }).click()
  await expect(edit).toContainText('Enter a whole number of at least 0.')
  await edit.getByRole('textbox', { name: label }).fill('4')
  await edit.getByRole('button', { name: 'Add to changes' }).click()
  await expect(row).toContainText('New ceiling4')
  await expect(row).toContainText('Not saved')
  await unsaved.getByRole('button', { name: 'Review changes' }).click()
  await expect(review).toContainText(`${label}: ceiling`)
  await expect(review).toContainText('FromNo ceiling')
  await expect(review).toContainText('To4')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  if (process.env.IGLU_SCREENSHOTS === '1') {
    await page.screenshot({ path: `../docs/screenshots/settings-ceiling-${project}.png` })
  }
  await review.getByRole('button', { name: 'Save 1 change' }).click()
  await expect(unsaved).toHaveCount(0)
  await expect(row).toContainText('Ceiling4')
  await expect(ceilingButton).toHaveText('Change ceiling')
  // The value itself is untouched, and its own change is separate.
  await expect(row.getByText('Changed', { exact: true })).toHaveCount(0)
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)

  // Removing it is a change of its own, named in the review.
  await ceilingButton.click()
  await expect(edit.getByRole('textbox', { name: label })).toHaveValue('4')
  await edit.getByRole('button', { name: 'Remove ceiling' }).click()
  await expect(row).toContainText('New ceilingNo ceiling')
  await unsaved.getByRole('button', { name: 'Review changes' }).click()
  await expect(review).toContainText('From4')
  await expect(review).toContainText('ToNo ceiling')
  await review.getByRole('button', { name: 'Save 1 change' }).click()
  await expect(row).toContainText('CeilingNo ceiling')
  await expect(ceilingButton).toHaveText('Set ceiling')
})

test('a policy admin gives a group its own value for a setting', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  const group = `Settings team ${project}`
  const label = 'Pull request igloos per person'
  const policy = `${group} · ${label}`
  await signInAs(page, 'Microsoft', 'Frank Foster')
  await page.goto('/admin/settings/igloos_resources')
  const id = await ensureGroup(page, group)
  // The policy is made afresh each run; one left by an earlier run is taken off and deleted first.
  await page.evaluate(
    async ({ id, policy }) => {
      const { policies } = (await (await fetch('/api/admin/policies')).json()) as { policies: { id: string; name: string }[] }
      const old = policies.find((p) => p.name === policy)
      if (old) {
        await fetch(`/api/admin/groups/${id}/policies/${old.id}`, { method: 'DELETE' })
        await fetch(`/api/admin/policies/${old.id}`, { method: 'DELETE' })
      }
    },
    { id, policy },
  )
  await page.reload()
  const row = page.getByRole('list', { name: 'Settings' }).getByRole('listitem').filter({ has: page.getByText(label, { exact: true }) })
  await row.getByText('Per-group values').click()
  const values = row.getByRole('list', { name: `Per-group values of ${label}` })
  const dialog = page.getByRole('dialog', { name: `${label}: a value for a group` })
  const ours = values.getByRole('listitem').filter({ has: page.getByRole('link', { name: group, exact: true }) })

  await row.getByRole('button', { name: `Add a value of ${label} for a group` }).click()
  await dialog.getByRole('combobox', { name: 'Group' }).selectOption({ label: group })
  await expect(dialog.getByRole('combobox', { name: 'Kept in' })).toHaveValue('')
  await expect(dialog.getByRole('combobox', { name: 'Kept in' })).toContainText(`A new policy: ${policy}`)
  await dialog.getByRole('textbox', { name: label }).fill('x')
  await dialog.getByRole('button', { name: 'Save value' }).click()
  await expect(dialog).toContainText('Enter a whole number')
  await dialog.getByRole('textbox', { name: label }).fill('3')
  await dialog.getByRole('button', { name: 'Save value' }).click()
  await expect(dialog).toHaveCount(0)
  await expect(row.getByRole('status')).toHaveText(`${group} has its own value now. It is in force.`)
  await expect(ours).toContainText('3')
  await expect(ours).toContainText(`Through ${policy} v1 · nobody yet`)

  // Again for the same group: the value goes in the policy that holds it.
  await row.getByRole('button', { name: `Add a value of ${label} for a group` }).click()
  await dialog.getByRole('combobox', { name: 'Group' }).selectOption({ label: group })
  await expect(dialog.getByRole('combobox', { name: 'Kept in' })).toContainText(`${policy} (sets it now)`)
  await expect(dialog.getByRole('textbox', { name: label })).toHaveValue('3')
  await dialog.getByRole('textbox', { name: label }).fill('5')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  if (process.env.IGLU_SCREENSHOTS === '1') {
    await page.screenshot({ path: `../docs/screenshots/settings-group-value-dialog-${project}.png` })
  }
  await dialog.getByRole('button', { name: 'Save value' }).click()
  await expect(ours).toContainText(`Through ${policy} v2 · nobody yet`)
  await expect(ours).toContainText('5')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  if (process.env.IGLU_SCREENSHOTS === '1') {
    await row.scrollIntoViewIfNeeded()
    await page.screenshot({ path: `../docs/screenshots/settings-group-values-${project}.png` })
  }
})
