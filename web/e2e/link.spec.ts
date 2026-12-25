import { expect, overflow, scan, settled, signInAs, test } from './helpers'

// Each project links and unlinks someone no other test signs in as with
// GitHub, so the projects can run side by side.
const people: Record<string, string> = { desktop: 'Kim Khan', 'phone-360': 'Alice Adams' }

test('link GitHub from the profile, then unlink it', async ({ page }, testInfo) => {
  const person = people[testInfo.project.name]
  // The viewport only: this person's session list below grows with every test run.
  const shot = async (name: string) => {
    if (process.env.IGLU_SCREENSHOTS === '1') {
      await page.screenshot({ path: `../docs/screenshots/${name}-${testInfo.project.name}.png` })
    }
  }
  await signInAs(page, 'Microsoft', person)
  await page.goto('/profile')
  const accounts = page.getByRole('list', { name: 'Linked accounts' }).getByRole('listitem')
  const unlinkGitHub = page.getByRole('button', { name: 'Unlink GitHub' })
  const confirm = page.getByRole('dialog').getByRole('button', { name: 'Unlink GitHub' })
  await expect(accounts.first()).toContainText('Microsoft')

  // An earlier run may have stopped with GitHub still linked.
  await expect(page.getByRole('button', { name: /^(Link|Unlink) GitHub$/ })).toBeVisible()
  if (await unlinkGitHub.isVisible()) {
    await unlinkGitHub.click()
    await confirm.click()
    await expect(page.getByRole('status').filter({ hasText: 'GitHub unlinked.' })).toBeVisible()
  }

  // One account: the other provider is offered, with the reason to link it.
  await expect(accounts).toHaveCount(2)
  await expect(accounts.nth(1)).toContainText('Not linked. Link GitHub to browse GitHub repositories.')
  await expect(page.getByText('This is the only account you can sign in with, so it can’t be unlinked.')).toBeVisible()
  await expect(page.getByRole('button', { name: 'Unlink Microsoft' })).toHaveCount(0)

  // An old sign-in is asked for again first (the server's own check is in link_test.go).
  const refusal = { status: 403, json: { error: 'step_up_required', message: 'Sign in again.', details: { sign_in: '/auth/login/company?fresh=true' } } }
  await page.route('**/api/me/link/github', (route) => route.fulfill(refusal), { times: 1 })
  await page.getByRole('button', { name: 'Link GitHub' }).click()
  const again = page.getByRole('dialog', { name: 'Sign in again to continue' })
  await expect(again.getByRole('link', { name: 'Sign in again' })).toHaveAttribute('href', '/auth/login/company?fresh=true')
  await again.getByRole('button', { name: 'Cancel' }).click()

  // Linking goes to the provider (the mock picker) and comes back here.
  await page.getByRole('button', { name: 'Link GitHub' }).click()
  await expect(page.getByRole('heading', { name: 'Choose who to sign in as' })).toBeVisible()
  await page.getByRole('link', { name: person }).click()
  await expect(page.getByRole('status').filter({ hasText: 'GitHub linked. You can sign in with either account.' })).toBeVisible()
  await expect(page).toHaveURL(/\/profile$/)
  await expect(accounts.nth(1)).toContainText('GitHub')
  await expect(accounts.nth(1)).toContainText('Linked')
  await expect(accounts.first()).toContainText('Only an admin can unlink it')
  await expect(page.getByRole('button', { name: 'Unlink Microsoft' })).toHaveCount(0)
  await expect(page.locator('[data-tour="user-menu"]')).toContainText(person)
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot('profile-linked')

  // Unlinking asks first, says what will happen, and Escape backs out.
  await unlinkGitHub.click()
  const dialog = page.getByRole('dialog', { name: 'Unlink GitHub?' })
  await expect(dialog).toContainText('sessions signed in with GitHub will end')
  await expect(dialog).not.toContainText('signed out')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot('profile-unlink')
  await page.keyboard.press('Escape')
  await expect(dialog).toBeHidden()
  await expect(unlinkGitHub).toBeFocused()

  await page.route('**/api/me/identities/github', (route) => route.fulfill(refusal), { times: 1 })
  await unlinkGitHub.click()
  await confirm.click()
  await again.getByRole('button', { name: 'Cancel' }).click()
  await expect(dialog).toBeHidden()

  await unlinkGitHub.click()
  await confirm.click()
  await expect(page.getByRole('status').filter({ hasText: 'GitHub unlinked.' })).toBeVisible()
  await expect(accounts.nth(1)).toContainText('Not linked')
  await expect(page.locator('[data-tour="user-menu"]')).toContainText(person)

  // An admin can take an account off somebody else.
  await page.getByRole('button', { name: 'Link GitHub' }).click()
  await page.getByRole('link', { name: person }).click()
  await expect(page.getByRole('status').filter({ hasText: 'GitHub linked.' })).toBeVisible()
  await page.getByRole('button', { name: 'Sign out', exact: true }).click()
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.goto('/admin/users')
  await page.getByRole('searchbox', { name: 'Search' }).fill(person)
  await page.getByRole('button', { name: `Unlink an account of ${person}` }).click()
  const choice = page.getByRole('dialog', { name: `Unlink an account of ${person}` })
  await expect(choice.getByRole('button', { name: 'Unlink', exact: true })).toBeDisabled()
  await choice.getByRole('radio', { name: 'GitHub' }).check()
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot('users-unlink')
  await choice.getByRole('button', { name: 'Unlink GitHub' }).click()
  await expect(page.getByRole('status').filter({ hasText: `${person} can no longer sign in with GitHub.` })).toBeVisible()
  await expect(page.getByRole('button', { name: `Unlink an account of ${person}` })).toHaveCount(0)
})

test('a failed link is explained in fixed words, never with text from the address', async ({ page }, testInfo) => {
  // No sign-in of its own: the page is the same for everyone, so it borrows a quiet person.
  await signInAs(page, 'Microsoft', testInfo.project.name === 'desktop' ? 'Nina Nash' : 'Pete Park')
  await page.goto('/profile?link_error=taken')
  await expect(page.getByRole('alert')).toContainText('already belongs to someone else in Iglu')
  await expect(page).toHaveURL(/\/profile$/)
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  await page.goto('/profile?link_error=%3Cb%3Epwned%3C%2Fb%3E')
  await expect(page.getByRole('alert')).toHaveText('Linking didn’t complete. Try again.')
  await page.goto('/profile?linked=%3Cb%3Epwned')
  await expect(page.getByRole('heading', { name: 'Linked accounts' })).toBeVisible()
  await expect(page.getByText('pwned')).toHaveCount(0)
})
