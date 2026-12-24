import type { Page } from '@playwright/test'
import { expect, overflow, scan, settled, signInAs, test } from './helpers'

const shot = async (page: Page, name: string, project: string) => {
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/${name}-${project}.png`, fullPage: true })
}

// The database outlives a run, so every run makes roles under names of its own.
const unique = (project: string, what: string) => `e2e_${what}_${project.replace(/\W/g, '_')}_${Date.now().toString(36)}`

async function openNewRole(page: Page) {
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.getByRole('link', { name: 'Admin', exact: true }).click()
  await page.getByRole('link', { name: 'New role' }).click()
  await expect(page.getByRole('heading', { name: 'New role', level: 1 })).toBeVisible()
}

async function deleteRole(page: Page, name: string) {
  await page.getByRole('button', { name: 'Delete role' }).click()
  const dialog = page.getByRole('dialog', { name: `Delete ${name}?` })
  await dialog.getByRole('button', { name: 'Delete role' }).click()
  await expect(page.getByRole('heading', { name: 'Roles & admins', level: 1 })).toBeVisible()
  await expect(page.getByText(`${name} deleted.`)).toHaveRole('status')
  await expect(page.getByRole('list', { name: 'Roles' })).toBeVisible()
  await expect(page.getByRole('link', { name, exact: true })).toHaveCount(0)
}

test('an admin creates a role, changes it and deletes it', async ({ page }, testInfo) => {
  const name = unique(testInfo.project.name, 'lead')
  await openNewRole(page)

  await page.getByRole('textbox', { name: 'Name' }).fill(name)
  await page.getByRole('textbox', { name: 'Description' }).fill('Leads a team')
  const parents = page.getByRole('group', { name: 'Inherits from' })
  await parents.getByRole('checkbox', { name: 'helpdesk' }).check()
  await expect(page.getByRole('img', { name: `${name} inherits from helpdesk, and through it from viewer.` })).toBeVisible()

  // What a parent gives is marked; what the role gives itself is ticked.
  await expect(page.getByRole('checkbox', { name: 'users.suspend' })).toHaveAccessibleDescription(/Inherited from helpdesk/)
  await page.getByRole('checkbox', { name: 'groups.members.manage' }).check()
  await expect(page.locator('[data-tour="role-gives"]')).toHaveText('17 permissions, 16 inherited')

  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'role-editor', testInfo.project.name)

  await page.getByRole('button', { name: 'Create role' }).click()
  await expect(page.getByRole('heading', { name, level: 1 })).toBeVisible()
  await expect(page.locator('[data-tour="role-facts"]')).toContainText('Custom')
  await expect(page.locator('[data-tour="role-facts"]')).toContainText('17 permissions, 16 inherited')

  await page.getByRole('link', { name: 'Edit' }).click()
  await expect(page.getByRole('heading', { name: `Edit ${name}`, level: 1 })).toBeVisible()
  await expect(page.getByRole('textbox', { name: 'Description' })).toHaveValue('Leads a team')
  await expect(parents.getByRole('checkbox', { name: 'helpdesk' })).toBeChecked()
  // A role cannot inherit from itself.
  await expect(parents.getByRole('checkbox', { name, exact: true })).toHaveCount(0)
  await page.getByRole('checkbox', { name: 'groups.members.manage' }).uncheck()
  await page.getByRole('checkbox', { name: 'budgets.manage' }).check()
  await expect(page.locator('[data-tour="role-impact"]')).toHaveText('Nobody holds this role yet, so saving changes nobody’s permissions.')
  await page.getByRole('button', { name: 'Save changes' }).click()

  await expect(page.getByRole('heading', { name, level: 1 })).toBeVisible()
  const finance = page.getByRole('list', { name: 'Finance' }).getByRole('listitem')
  await expect(finance.filter({ hasText: 'budgets.manage' })).toContainText('Own')
  await expect(page.getByText('groups.members.manage')).toHaveCount(0)

  await deleteRole(page, name)
})

test('a refusal is shown where it can be fixed, and nothing is lost', async ({ page }) => {
  await openNewRole(page)
  await page.getByRole('textbox', { name: 'Name' }).fill('viewer')
  await page.getByRole('textbox', { name: 'Description' }).fill('Mine')
  await page.getByRole('button', { name: 'Create role' }).click()
  await expect(page.getByRole('textbox', { name: 'Name' })).toHaveAccessibleDescription('A role named "viewer" already exists.')
  await expect(page.getByRole('textbox', { name: 'Description' })).toHaveValue('Mine')

  // The audit log is not the admin's to give (spec §4.1).
  await page.getByRole('textbox', { name: 'Name' }).fill('reads_audit')
  await expect(page.getByRole('checkbox', { name: 'audit.read', exact: true })).toHaveAccessibleDescription(/You do not hold it/)
  await expect(page.getByRole('checkbox', { name: 'users.suspend' })).not.toHaveAccessibleDescription(/You do not hold it/)
  await page.getByRole('checkbox', { name: 'audit.read', exact: true }).check()
  await page.getByRole('button', { name: 'Create role' }).click()
  await expect(page.getByRole('alert')).toContainText('You do not hold: audit.read.')
})

test('leaving with unsaved changes asks first', async ({ page }) => {
  await openNewRole(page)
  await page.getByRole('textbox', { name: 'Name' }).fill('half_done')
  const leave = page.getByRole('dialog', { name: 'Leave without saving?' })
  await page.goBack()
  await expect(leave).toBeVisible()
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  await leave.getByRole('button', { name: 'Stay here' }).click()
  await expect(leave).toHaveCount(0)
  await expect(page.getByRole('textbox', { name: 'Name' })).toHaveValue('half_done')
  // Back again at once: the dialog that just closed does not close this one.
  await page.goBack()
  await expect(leave).toBeVisible()
  await leave.getByRole('button', { name: 'Stay here' }).evaluate((stay: HTMLElement) => {
    stay.click()
    history.back()
  })
  await leave.getByRole('button', { name: 'Leave' }).click()
  await expect(page.getByRole('heading', { name: 'Roles & admins', level: 1 })).toBeVisible()
  // Nothing typed, nothing asked.
  await page.getByRole('link', { name: 'New role' }).click()
  await page.goBack()
  await expect(page.getByRole('heading', { name: 'Roles & admins', level: 1 })).toBeVisible()
  await expect(leave).toHaveCount(0)
  // Signing out is a choice made already: it is not asked about once done.
  await page.getByRole('link', { name: 'New role' }).click()
  await page.getByRole('textbox', { name: 'Name' }).fill('half_done')
  await page.getByRole('button', { name: 'Sign out' }).click()
  await expect(page).toHaveURL(/\/sign-in$/)
  await expect(leave).toHaveCount(0)
})

test('an old sign-in is renewed and the person comes back to their work', async ({ page }, testInfo) => {
  const name = unique(testInfo.project.name, 'stepup')
  await openNewRole(page)
  await page.getByRole('textbox', { name: 'Name' }).fill(name)
  await page.getByRole('checkbox', { name: 'groups.members.manage' }).check()

  // The mock always signs in fresh, so the server's refusal of an old sign-in is played once.
  await page.route('**/api/admin/roles', (route) =>
    route.request().method() === 'POST'
      ? route.fulfill({ status: 403, json: { error: 'step_up_required', message: "Sign in again to confirm it's you, then try again.", details: { sign_in: '/auth/login/microsoft?fresh=true' } } })
      : route.fallback(),
  )
  await page.getByRole('button', { name: 'Create role' }).click()
  const dialog = page.getByRole('dialog', { name: 'Sign in again to continue' })
  await expect(dialog).toContainText('Your changes are kept')
  await page.unroute('**/api/admin/roles')

  await dialog.getByRole('link', { name: 'Sign in again' }).click()
  await page.getByRole('link', { name: 'Carol Clark' }).click()
  await expect(page).toHaveURL(/\/admin\/roles\/new$/)
  // By its words: the dashboard's loading skeleton is a status too, for a moment after signing in.
  await expect(page.getByText('You’re signed in again')).toHaveRole('status')
  await expect(page.getByRole('textbox', { name: 'Name' })).toHaveValue(name)
  await expect(page.getByRole('checkbox', { name: 'groups.members.manage' })).toBeChecked()

  await page.getByRole('button', { name: 'Create role' }).click()
  await expect(page.getByRole('heading', { name, level: 1 })).toBeVisible()
  await deleteRole(page, name)
})

test('what somebody else saved during the sign-in is not undone by the kept work', async ({ page }, testInfo) => {
  const name = unique(testInfo.project.name, 'meanwhile')
  await openNewRole(page)
  await page.getByRole('textbox', { name: 'Name' }).fill(name)
  await page.getByRole('button', { name: 'Create role' }).click()
  await expect(page.getByRole('heading', { name, level: 1 })).toBeVisible()
  await page.getByRole('link', { name: 'Edit' }).click()
  await page.getByRole('textbox', { name: 'Description' }).fill('Mine')
  const role = `/api/admin/roles/${/roles\/([^/]+)\/edit$/.exec(page.url())![1]}`
  await page.route(`**${role}`, (route) => route.fulfill({ status: 403, json: { error: 'step_up_required', message: 'Sign in again.', details: { sign_in: '/auth/login/microsoft?fresh=true' } } }))
  await page.getByRole('button', { name: 'Save' }).click()
  const dialog = page.getByRole('dialog', { name: 'Sign in again to continue' })
  await expect(dialog).toBeVisible()
  await page.unroute(`**${role}`)
  const saved = await page.evaluate(
    async ([path, name]) =>
      (await fetch(path, { method: 'PATCH', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ version: 1, name, description: 'Theirs', parents: [], permissions: [] }) })).status,
    [role, name],
  )
  expect(saved).toBe(200)

  await dialog.getByRole('link', { name: 'Sign in again' }).click()
  await page.getByRole('link', { name: 'Carol Clark' }).click()
  await expect(page.getByRole('textbox', { name: 'Description' })).toHaveValue('Mine')
  await page.getByRole('button', { name: 'Save' }).click()
  await expect(page.getByRole('alert')).toContainText('changed')
  await page.reload()
  await expect(page.getByRole('textbox', { name: 'Description' })).toHaveValue('Theirs')
  await page.goto(page.url().replace(/\/edit$/, ''))
  await deleteRole(page, name)
})

test('someone who cannot change roles is offered no way to, and is told why the editor is closed', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Erin Evans') // auditor: reads roles
  await page.goto('/admin/roles')
  await expect(page.getByRole('list', { name: 'Roles' })).toBeVisible()
  await expect(page.getByRole('link', { name: 'New role' })).toHaveCount(0)

  await page.goto('/admin/roles/new')
  await expect(page.getByRole('heading', { name: 'You can’t change roles' })).toBeVisible()
  await expect(page.getByRole('alert')).toContainText('roles.manage')
})

test('a built-in role has no Edit or Delete', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.goto('/admin/roles')
  await page.getByRole('link', { name: 'viewer', exact: true }).click()
  await expect(page.getByRole('heading', { name: 'viewer', level: 1 })).toBeVisible()
  await expect(page.getByRole('link', { name: 'Edit' })).toHaveCount(0)
  await expect(page.getByRole('button', { name: 'Delete role' })).toHaveCount(0)
})
