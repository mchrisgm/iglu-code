import type { Browser, Page } from '@playwright/test'
import { expect, overflow, scan, settled, signInAs, skipFirstRun, test } from './helpers'

// Sign-in with the firm's own OpenID Connect provider (extension spec §34). It
// changes what every sign-in page offers, so it runs alone, after the rest.
test.describe.configure({ mode: 'serial' })

const settings = '/admin/settings/identity_sessions'

const shot = async (page: Page, name: string) => {
  if (process.env.IGLU_SCREENSHOTS !== '1') return
  await page.screenshot({ path: `../docs/screenshots/${name}-desktop.png` })
  await page.setViewportSize({ width: 360, height: 740 })
  await page.screenshot({ path: `../docs/screenshots/${name}-phone-360.png` })
  await page.setViewportSize({ width: 1280, height: 800 })
}

/** Checks the page as it stands at both sizes: WCAG 2.2 AA, and nothing wider than a phone. */
const sound = async (page: Page) => {
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  await page.setViewportSize({ width: 360, height: 740 })
  expect(await overflow(page)).toBe(0)
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  await page.setViewportSize({ width: 1280, height: 800 })
}

const change = (page: Page, body: object) =>
  page.evaluate(
    (body) => fetch('/api/admin/settings', { method: 'PATCH', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) }).then((r) => r.status),
    body,
  )

/** A browser of its own at an address of its own, since requests are limited for each address. */
const browserAt = async (browser: Browser, address: string) => {
  const page = await (await browser.newContext({ baseURL: 'http://localhost:8787', extraHTTPHeaders: { 'X-Forwarded-For': address } })).newPage()
  await skipFirstRun(page)
  return page
}

/** Picks a person at the mock provider. The heading comes first: Iglu's own pages have links with people's names too. */
const pick = async (page: Page, person: string) => {
  await expect(page.getByRole('heading', { name: 'Choose who to sign in as' })).toBeVisible()
  await page.getByRole('link', { name: person }).click()
}

const asCarol = async (page: Page) => {
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await expect(page.getByRole('button', { name: 'Sign out', exact: true })).toBeVisible()
}

/** Microsoft and GitHub only, with nothing set about OpenID Connect. */
const asNew = async (page: Page) => {
  await asCarol(page)
  const keys = ['login_providers', 'oidc_issuer', 'oidc_name']
  expect(await change(page, { changes: keys.map((k) => ({ key: `identity.${k}`, reset: true })), disable_oidc_accounts: true })).toBe(200)
}

test.beforeAll(async ({ browser }) => {
  const page = await browser.newPage()
  await asNew(page)
  await page.close()
})

test.afterAll(async ({ browser }) => {
  const page = await browser.newPage()
  await asNew(page)
  await page.close()
})

test('an admin tests the firm’s own provider and sees what it sends', async ({ page }) => {
  await asCarol(page)
  await page.goto(settings)
  const panel = page.getByRole('region', { name: 'OpenID Connect sign-in' })
  await expect(panel.getByLabel('callback address', { exact: true })).toHaveText('http://localhost:8787/auth/callback/oidc')

  // A provider that falls short still passes, with what to do about it.
  await panel.getByRole('button', { name: 'Test sign-in' }).click()
  await expect(page.getByRole('heading', { name: 'Choose who to sign in as' })).toBeVisible()
  await page.getByRole('checkbox', { name: 'Give no refresh token' }).check()
  await page.getByRole('checkbox', { name: 'Leave out when they signed in' }).check()
  await sound(page)
  await pick(page, 'Alice Adams')
  await expect(panel.getByText('The test has finished. Tested by Carol Clark')).toBeVisible()
  await expect(panel.getByText('Passed', { exact: true })).toBeVisible()
  await expect(panel.getByRole('list', { name: 'What to look at' }).getByRole('listitem')).toHaveCount(2)
  await sound(page)

  await panel.getByRole('button', { name: 'Test sign-in' }).click()
  await pick(page, 'Alice Adams')
  await expect(panel.getByText('Arrived and worked. Lasts 90 days')).toBeVisible()
  await expect(panel.getByText('mock-sub-alice')).toBeVisible()
  await expect(panel.getByRole('list', { name: 'What to look at' })).toHaveCount(0)
  // She is still Carol: the test signed nobody in.
  await expect(panel.getByRole('button', { name: 'Test sign-in' })).toBeEnabled()
  await panel.scrollIntoViewIfNeeded()
  await shot(page, 'oidc-test')
})

test('people sign in with it once it is on, until the firm changes provider', async ({ page, browser }) => {
  test.slow()
  await asCarol(page)
  expect(await change(page, { changes: [{ key: 'identity.login_providers', value: ['microsoft', 'github', 'oidc'] }, { key: 'identity.oidc_name', value: 'Firm ID' }] })).toBe(200)

  // Theo links his account, and signs in with it.
  const theo = await browserAt(browser, '10.90.34.6')
  await signInAs(theo, 'Microsoft', 'Theo Tran')
  await expect(theo.getByRole('button', { name: 'Sign out', exact: true })).toBeVisible()
  await theo.evaluate(() => fetch('/api/me/identities/oidc', { method: 'DELETE' })) // left by a run that stopped half way
  await theo.goto('/profile')
  const accounts = theo.getByRole('region', { name: 'Linked accounts' })
  await accounts.getByRole('button', { name: /^Link Firm ID/ }).click()
  await pick(theo, 'Theo Tran')
  await expect(accounts.getByText('Firm ID linked. You can sign in with either account.')).toBeVisible()
  await theo.getByRole('button', { name: 'Sign out', exact: true }).click()
  await expect(theo.getByRole('link', { name: 'Sign in with Firm ID' })).toBeVisible()
  await sound(theo)
  await shot(theo, 'oidc-sign-in')
  await theo.getByRole('link', { name: 'Sign in with Firm ID' }).click()
  await pick(theo, 'Theo Tran')
  await expect(theo.getByRole('button', { name: 'Sign out', exact: true })).toBeVisible()
  await theo.goto('/profile')
  await expect(theo.getByRole('region', { name: 'Account', exact: true })).toContainText('Firm ID')

  // Another issuer cuts those accounts off, so the admin confirms it.
  await page.goto(settings)
  await page.getByRole('button', { name: 'Change OpenID Connect issuer' }).click()
  const edit = page.getByRole('dialog', { name: 'OpenID Connect issuer' })
  await edit.getByRole('textbox', { name: 'OpenID Connect issuer' }).fill('https://login.other.example')
  await edit.getByRole('button', { name: 'Add to changes' }).click()
  await page.getByRole('button', { name: 'Review changes' }).click()
  const review = page.getByRole('dialog', { name: 'Review 1 change' })
  await review.getByRole('button', { name: 'Save 1 change' }).click()
  await expect(review.getByRole('alert')).toContainText('an account at the OpenID Connect provider set now')
  await sound(page)
  await shot(page, 'oidc-other-provider')
  await review.getByRole('button', { name: 'Disable those accounts and save' }).click()
  await expect(page.getByText('1 setting changed. It is in force now.')).toBeVisible()
  await expect(page.getByRole('region', { name: 'OpenID Connect sign-in' })).toBeVisible()

  // His session there is over. With Microsoft he can link the new account.
  await theo.goto('/profile')
  await expect(theo.getByRole('link', { name: 'Sign in with Microsoft' })).toBeVisible()
  const again = await browserAt(browser, '10.90.34.7')
  await signInAs(again, 'Microsoft', 'Theo Tran')
  await expect(again.getByRole('button', { name: 'Sign out', exact: true })).toBeVisible()
  await again.goto('/profile')
  const held = again.getByRole('region', { name: 'Linked accounts' })
  await expect(held.getByText('Sign-in disabled')).toBeVisible()
  await held.getByRole('button', { name: 'Link Firm ID again' }).click()
  await pick(again, 'Theo Tran')
  await expect(held.getByText('Firm ID linked. You can sign in with either account.')).toBeVisible()
  await expect(held.getByText('Sign-in disabled')).toHaveCount(0)
  // Back to one account, for the next run.
  await held.getByRole('button', { name: 'Unlink Firm ID' }).click()
  await again.getByRole('dialog').getByRole('button', { name: /^Unlink/ }).click()
  await expect(held.getByText('Firm ID unlinked.')).toBeVisible()
})

test('a sign-in that fails there names the provider and gives a reference', async ({ page }) => {
  await page.goto('/auth/callback/oidc?code=alice&state=old')
  const alert = page.getByRole('alert')
  await expect(alert).toContainText('Sign-in with Firm ID didn’t complete. Try again.')
  await expect(alert.locator('code')).toHaveText(/^[0-9a-f]{32}$/)
  await sound(page)
  await page.goto('/sign-in?error=not_fresh&provider=oidc')
  await expect(alert).toContainText('Firm ID didn’t confirm that you signed in just now')
  await expect(alert.getByRole('link', { name: 'Back to Iglu' })).toBeVisible()
  await sound(page)
})
