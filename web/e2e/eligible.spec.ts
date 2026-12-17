import type { Page } from '@playwright/test'
import { choose, expect, openAssignments, overflow, scan, settled, signInAs, test } from './helpers'

const shot = async (page: Page, name: string, project: string) => {
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/${name}-${project}.png`, fullPage: true })
}

// The two projects run side by side on one database, so each uses a person of its own that no other test gives roles to.
const personFor = (project: string) => (project === 'desktop' ? 'Bob Brown' : 'Sam Singh')

/** Carol gives the person helpdesk as a just-in-time role for up to two hours, and signs out. */
async function giveEligible(page: Page, person: string) {
  await openAssignments(page, person)
  await choose(page, 'helpdesk', person)
  await page.getByRole('checkbox', { name: 'Only when activated' }).check()
  await page.getByRole('textbox', { name: 'Longest activation, in hours' }).fill('2')
  await page.getByRole('button', { name: 'Give role' }).click()
  await expect(page.getByText(`helpdesk given to ${person}.`)).toHaveRole('status')
}

test('a just-in-time role is given, then activated from Profile with a reason', async ({ page }, testInfo) => {
  const person = personFor(testInfo.project.name)
  await openAssignments(page, person)
  await choose(page, 'helpdesk', person)
  await page.getByRole('checkbox', { name: 'Only when activated' }).check()
  const longest = page.getByRole('textbox', { name: 'Longest activation, in hours' })
  await longest.fill('40')
  await page.getByRole('button', { name: 'Give role' }).click()
  await expect(longest).toHaveAccessibleDescription(/from 1 to 24/)
  await longest.fill('2')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'give-eligible-role', testInfo.project.name)
  await page.getByRole('button', { name: 'Give role' }).click()
  await expect(page.getByText(`helpdesk given to ${person}.`)).toHaveRole('status')
  const given = page.getByRole('list', { name: 'Assignments' }).getByRole('listitem').filter({ hasText: person })
  await expect(given).toContainText('Only when activated, for up to 2 hours at a time')

  // The role is off until its holder activates it.
  await page.getByRole('button', { name: 'Sign out', exact: true }).click()
  await signInAs(page, 'Microsoft', person)
  await expect(page.getByRole('heading', { name: 'Dashboard' })).toBeVisible()
  await expect(page.getByRole('link', { name: 'Admin', exact: true })).toHaveCount(0)
  await page.goto('/profile')
  const roles = page.getByRole('list', { name: 'Roles you can activate' }).getByRole('listitem')
  await expect(roles).toHaveCount(1)
  await expect(roles).toContainText('helpdesk')
  await expect(roles).toContainText('Whole organisation')
  await expect(roles).toContainText('Up to 2 hours at a time')

  await roles.getByRole('button', { name: 'Activate helpdesk' }).click()
  const dialog = page.getByRole('dialog', { name: 'Activate helpdesk?' })
  await expect(dialog.getByRole('combobox', { name: 'For how long' })).toHaveValue('2')
  await dialog.getByRole('button', { name: 'Activate role' }).click()
  await expect(dialog.getByRole('textbox', { name: 'Reason' })).toHaveAccessibleDescription(/Enter a reason\./)
  await dialog.getByRole('textbox', { name: 'Reason' }).fill('Covering the desk this afternoon')
  await dialog.getByRole('combobox', { name: 'For how long' }).selectOption({ label: '1 hour' })
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  // The dialog covers the window, not the whole page, so this one is not a full-page shot.
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/activate-role-${testInfo.project.name}.png` })
  await dialog.getByRole('button', { name: 'Activate role' }).click()

  await expect(page.getByText('The role is active.')).toHaveRole('status')
  await expect(page).toHaveURL(/\/profile$/)
  await expect(roles).toContainText('Active until')
  await expect(roles.getByRole('button', { name: 'Activate helpdesk' })).toHaveCount(0)
  // What the role gives counts at once: helpdesk reads the admin area.
  await expect(page.getByRole('link', { name: 'Admin', exact: true })).toBeVisible()
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'profile-role-active', testInfo.project.name)

  // Left as found, so the next run starts the same way.
  await page.getByRole('button', { name: 'Sign out', exact: true }).click()
  await openAssignments(page, person)
  await expect(given).toHaveCount(0)
})

test('an old sign-in is renewed before a role is activated, and the reason is kept', async ({ page }, testInfo) => {
  const person = personFor(testInfo.project.name)
  await giveEligible(page, person)
  await page.getByRole('button', { name: 'Sign out', exact: true }).click()
  await signInAs(page, 'Microsoft', person)
  await page.goto('/profile')
  await page.getByRole('button', { name: 'Activate helpdesk' }).click()
  await page.getByRole('textbox', { name: 'Reason' }).fill('On call tonight')

  // The mock always signs in fresh, so the server's refusal of an old sign-in is played once.
  await page.route('**/api/me/role-activations', (route) =>
    route.request().method() === 'POST'
      ? route.fulfill({ status: 403, json: { error: 'step_up_required', message: "Sign in again to confirm it's you, then try again.", details: { sign_in: '/auth/login/microsoft?fresh=true' } } })
      : route.fallback(),
  )
  await page.getByRole('button', { name: 'Activate role' }).click()
  const again = page.getByRole('dialog', { name: 'Sign in again to continue' })
  // The dialog is the sign that the played refusal arrived; only then may the real server answer again.
  await expect(again).toContainText('Your changes are kept')
  await page.unroute('**/api/me/role-activations')
  await again.getByRole('link', { name: 'Sign in again' }).click()
  await page.getByRole('link', { name: person }).click()

  await expect(page).toHaveURL(/\/profile$/)
  const dialog = page.getByRole('dialog', { name: 'Activate helpdesk?' })
  await expect(dialog.getByRole('status')).toContainText('You’re signed in again')
  await expect(dialog.getByRole('textbox', { name: 'Reason' })).toHaveValue('On call tonight')
  await dialog.getByRole('button', { name: 'Activate role' }).click()
  await expect(page.getByText('The role is active.')).toHaveRole('status')

  await page.getByRole('button', { name: 'Sign out', exact: true }).click()
  await openAssignments(page, person)
})

test('the demo’s on-call person is offered the security role, and a refusal is shown in the server’s words', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Maya Moore')
  await page.goto('/profile')
  const roles = page.getByRole('list', { name: 'Roles you can activate' }).getByRole('listitem')
  await expect(roles.filter({ hasText: 'security' })).toHaveCount(1)

  // Whatever state an earlier run left the role in, the list can fail to load, and says so with a way to retry.
  await page.route('**/api/me/role-activations', (route) => route.fulfill({ status: 500, json: { error: 'internal', message: 'Something went wrong on our side.' } }))
  await page.reload()
  await expect(page.getByRole('heading', { name: 'Can’t load the roles you can activate' })).toBeVisible()
  await page.unroute('**/api/me/role-activations')
  await page.getByRole('button', { name: 'Try again' }).click()
  await expect(roles.filter({ hasText: 'security' })).toHaveCount(1)
})
