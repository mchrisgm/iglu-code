import type { Page } from '@playwright/test'
import { expect, overflow, scan, settled, signInAs, test } from './helpers'

const shot = async (page: Page, name: string, project: string) => {
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/${name}-${project}.png`, fullPage: true })
}

// The two projects run side by side on one database, so each gives roles to a person of its own that no other test uses.
const personFor = (project: string) => (project === 'desktop' ? 'Nina Nash' : 'Pete Park')

// A date field's value for a day some days from now, here.
const dayFromNow = (days: number) => {
  const d = new Date()
  d.setDate(d.getDate() + days)
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
}

/** Signs the person in once so Iglu knows them, then signs Carol (admin) in and opens Assignments without anything an earlier run left. */
async function openAssignments(page: Page, person: string) {
  await signInAs(page, 'Microsoft', person)
  await page.getByRole('button', { name: 'Sign out' }).click()
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.getByRole('link', { name: 'Admin', exact: true }).click()
  await page.getByRole('link', { name: 'Assignments' }).click()
  await expect(page.getByRole('list', { name: 'Assignments' })).toBeVisible()
  const left = page.getByRole('button', { name: new RegExp(`^Remove \\w+ from ${person}$`) })
  while ((await left.count()) > 0) {
    await left.first().click()
    await page.getByRole('dialog').getByRole('button', { name: 'Remove role' }).click()
    await expect(page.getByText(`removed from ${person}.`)).toBeVisible()
  }
}

async function choose(page: Page, role: string, person: string) {
  await page.getByRole('link', { name: 'Give a role' }).click()
  await expect(page.getByRole('heading', { name: 'Give a role', level: 1 })).toBeVisible()
  await page.getByRole('combobox', { name: 'Role' }).selectOption({ label: role })
  await page.getByRole('searchbox', { name: 'Person' }).fill(person.split(' ')[0].toLowerCase())
  await page.getByRole('button', { name: `Choose ${person}` }).click()
  await expect(page.locator('[data-tour="assignment-person"]')).toContainText(person)
}

test('an admin gives a role for some cost centres until a date, sees it end soon, and removes it', async ({ page }, testInfo) => {
  const person = personFor(testInfo.project.name)
  await openAssignments(page, person)
  await choose(page, 'security', person)

  await expect(page.getByRole('combobox', { name: 'Role' })).not.toHaveAccessibleDescription(/You cannot give/)
  await page.getByRole('checkbox', { name: 'Limit to cost centres' }).check()
  await page.getByRole('textbox', { name: 'Cost centres' }).fill('CC-100, CC-200')
  // Some of what the role gives only counts for the whole organisation.
  await expect(page.locator('[data-tour="assignment-scope-warning"]')).toContainText('ops.freeze')
  await expect(page.locator('[data-tour="assignment-scope-warning"]')).not.toContainText('ops.live.view')
  await page.getByLabel('End date').fill(dayFromNow(3))
  await page.getByRole('textbox', { name: 'Reason' }).fill('Covering the audit')

  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'give-role', testInfo.project.name)

  await page.getByRole('button', { name: 'Give role' }).click()
  await expect(page.getByRole('heading', { name: 'Roles & admins', level: 1 })).toBeVisible()
  await expect(page.getByText(`security given to ${person}.`)).toHaveRole('status')
  const row = page.getByRole('list', { name: 'Assignments' }).getByRole('listitem').filter({ hasText: person })
  await expect(row).toContainText('Cost centres CC-100, CC-200')
  await expect(row).toContainText('Ends in 3 days')
  await expect(row).toContainText('Covering the audit')

  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'assignments', testInfo.project.name)

  await row.getByRole('button', { name: `Remove security from ${person}` }).click()
  const dialog = page.getByRole('dialog', { name: `Remove security from ${person}?` })
  await dialog.getByRole('button', { name: 'Remove role' }).click()
  await expect(page.getByText(`security removed from ${person}.`)).toHaveRole('status')
  await expect(row).toHaveCount(0)
})

test('what is missing is asked for, and a refusal keeps the form', async ({ page }, testInfo) => {
  const person = personFor(testInfo.project.name)
  await openAssignments(page, person)
  await page.getByRole('link', { name: 'Give a role' }).click()
  await page.getByRole('button', { name: 'Give role' }).click()
  await expect(page.getByRole('combobox', { name: 'Role' })).toHaveAccessibleDescription('Choose a role.')
  await expect(page.getByRole('searchbox', { name: 'Person' })).toHaveAccessibleDescription('Search for a person and choose them.')

  // The audit log is not the admin's to give (spec §4.1).
  await page.goto('/admin/assignments')
  await choose(page, 'auditor', person)
  await expect(page.getByRole('combobox', { name: 'Role' })).toHaveAccessibleDescription(/^You cannot give this role, because you do not hold audit\.export, audit\.read/)
  await page.getByRole('button', { name: 'Give role' }).click()
  await expect(page.getByRole('alert')).toContainText('You do not hold')
  await expect(page.getByRole('combobox', { name: 'Role' })).toHaveValue(/.+/)
  await expect(page.locator('[data-tour="assignment-person"]')).toContainText(person)
})

test('an old sign-in is renewed and the form comes back filled in', async ({ page }, testInfo) => {
  const person = personFor(testInfo.project.name)
  await openAssignments(page, person)
  await choose(page, 'viewer', person)
  await page.getByRole('textbox', { name: 'Reason' }).fill('New starter')

  // The mock always signs in fresh, so the server's refusal of an old sign-in is played once.
  await page.route('**/api/admin/role-assignments', (route) =>
    route.request().method() === 'POST'
      ? route.fulfill({ status: 403, json: { error: 'step_up_required', message: "Sign in again to confirm it's you, then try again.", details: { sign_in: '/auth/login/microsoft?fresh=true' } } })
      : route.fallback(),
  )
  await page.getByRole('button', { name: 'Give role' }).click()
  const dialog = page.getByRole('dialog', { name: 'Sign in again to continue' })
  // The dialog is the sign that the played refusal arrived; only then may the real server answer again.
  await expect(dialog).toContainText('Your changes are kept')
  await page.unroute('**/api/admin/role-assignments')
  await dialog.getByRole('link', { name: 'Sign in again' }).click()
  await page.getByRole('link', { name: 'Carol Clark' }).click()

  await expect(page).toHaveURL(/\/admin\/assignments\/new$/)
  await expect(page.getByRole('status')).toContainText('You’re signed in again')
  await expect(page.locator('[data-tour="assignment-person"]')).toContainText(person)
  await expect(page.getByRole('textbox', { name: 'Reason' })).toHaveValue('New starter')
  await page.getByRole('button', { name: 'Give role' }).click()
  await expect(page.getByText(`viewer given to ${person}.`)).toHaveRole('status')

  await page.getByRole('button', { name: `Remove viewer from ${person}` }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Remove role' }).click()
  await expect(page.getByText(`viewer removed from ${person}.`)).toHaveRole('status')
})

test('someone who only reads roles sees assignments and no way to change them', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Erin Evans') // auditor: reads roles
  await page.goto('/admin/assignments')
  await expect(page.getByRole('list', { name: 'Assignments' })).toBeVisible()
  await expect(page.getByRole('link', { name: 'Give a role' })).toHaveCount(0)
  await expect(page.getByRole('button', { name: /^Remove / })).toHaveCount(0)

  await page.goto('/admin/assignments/new')
  await expect(page.getByRole('heading', { name: 'You can’t give roles' })).toBeVisible()
  await expect(page.getByRole('alert')).toContainText('roles.assign')
})
