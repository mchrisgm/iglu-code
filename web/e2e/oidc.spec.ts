import { createHash, randomBytes } from 'node:crypto'
import type { Browser, Locator, Page } from '@playwright/test'
import { expect, igluAdmin, overflow, scan, settled, signInAs, skipFirstRun, test } from './helpers'

// Sign-in with the firm's own OpenID Connect provider (extension spec §34). It
// changes what every sign-in page offers, so it runs alone, after the rest.
test.describe.configure({ mode: 'serial' })

const settings = '/admin/settings/identity_sessions'

const shot = async (page: Page, name: string, of?: Locator) => {
  if (process.env.IGLU_SCREENSHOTS !== '1') return
  await of?.scrollIntoViewIfNeeded()
  await page.screenshot({ path: `../docs/screenshots/${name}-desktop.png` })
  await page.setViewportSize({ width: 360, height: 740 })
  await of?.scrollIntoViewIfNeeded()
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
  expect(igluAdmin(['company-provider', 'microsoft'])).toContain('microsoft is')
  await asCarol(page)
  const keys = ['login_providers', 'oidc_issuer', 'oidc_name', 'oidc_groups_source', 'scim_enabled', 'scim_required']
  expect(await change(page, { changes: keys.map((k) => ({ key: `identity.${k}`, reset: true })), disable_oidc_accounts: true, suspend_left_out: true })).toBe(200)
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
  await review.getByRole('button', { name: 'Confirm the new provider and save' }).click()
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

test('the provider pushes its people and groups with a token an admin made', async ({ page }) => {
  test.slow()
  await asCarol(page)
  await page.evaluate(async () => {
    const { tokens } = (await (await fetch('/api/admin/scim')).json()) as { tokens: { id: string }[] }
    for (const t of tokens) await fetch(`/api/admin/scim/tokens/${t.id}`, { method: 'DELETE' }) // left by a run that stopped half way
  })
  await page.goto(settings)
  const panel = page.getByRole('region', { name: 'SCIM directory' })
  await expect(panel.getByLabel('SCIM address', { exact: true })).toHaveText('http://localhost:8787/scim/v2')
  await expect(panel).toContainText('Turn on “Take people and groups by SCIM” below.')
  expect(await change(page, { changes: [{ key: 'identity.scim_enabled', value: true }] })).toBe(200)
  await page.reload()

  // The token is shown once, and Iglu gets only its hash.
  await panel.getByRole('button', { name: 'Make a token' }).click()
  const dialog = page.getByRole('dialog')
  await dialog.getByRole('button', { name: 'Make token' }).click()
  await expect(dialog.getByText('Say where the token is used.')).toBeVisible()
  await dialog.getByRole('textbox', { name: 'Label' }).fill('Firm ID')
  await sound(page)
  const sent = page.waitForRequest((r) => r.method() === 'POST' && r.url().endsWith('/api/admin/scim/tokens'))
  await dialog.getByRole('button', { name: 'Make token' }).click()
  const token = (await dialog.getByLabel('token', { exact: true }).textContent()) ?? ''
  expect(token).toMatch(/^iglu_scim_[0-9a-f]{64}$/)
  expect((await sent).postData()).not.toContain(token)
  await sound(page)
  await dialog.getByRole('button', { name: 'I have copied it' }).click()
  const tokens = panel.getByRole('list', { name: 'Tokens' })
  await expect(tokens).toContainText('Never used')

  // The simulated provider sends the directory, once it has the right token.
  await panel.getByRole('link', { name: 'Open the simulated provider' }).click()
  await page.getByLabel('SCIM token').fill('iglu_scim_wrong')
  await page.getByRole('button', { name: 'Send everybody' }).click()
  await expect(page.getByRole('alert')).toContainText('Iglu does not take this token.')
  await page.getByLabel('SCIM token').fill(token)
  await page.getByRole('button', { name: 'Send everybody' }).click()
  await expect(page.getByText(/^Sent\. It took \d+ requests, and Iglu took them all\.$/)).toBeVisible()
  await page.getByRole('button', { name: 'A group gets another name' }).click()
  await expect(page.getByText(/^Sent\. It took 2 requests/)).toBeVisible()
  await sound(page)
  await shot(page, 'scim-provider')
  await page.goto(settings)
  await expect(panel.getByText('Turn on “Take')).toHaveCount(0)
  await expect(tokens).not.toContainText('Never used')
  await expect(panel.getByText('None yet')).toHaveCount(0)
  await sound(page)
  await panel.scrollIntoViewIfNeeded()
  await shot(page, 'scim-directory')

  // Its groups can be chosen for a role by name, also before they count.
  await page.goto('/admin/assignments/new')
  await page.getByRole('combobox', { name: 'Give it to' }).selectOption('An OpenID Connect group')
  await page.getByRole('textbox', { name: 'Group' }).fill('analy')
  const found = page.getByRole('list', { name: 'Groups in the directory' })
  await expect(found.getByRole('listitem')).toHaveCount(1)
  await sound(page)
  await found.getByRole('button', { name: 'Choose Research analysts' }).click()
  await expect(page.getByRole('list', { name: 'Group chosen' })).toContainText('Research analysts')
  await sound(page)

  // Revoking the token shuts the provider out at once.
  await page.goto(settings)
  await tokens.getByRole('button', { name: 'Revoke Firm ID' }).click()
  await dialog.getByRole('button', { name: 'Revoke token' }).click()
  await expect(panel.getByText('Firm ID is revoked.')).toBeVisible()
  await page.goto('/mock/scim')
  await page.getByLabel('SCIM token').fill(token)
  await page.getByRole('button', { name: 'Somebody joins' }).click()
  await expect(page.getByRole('alert')).toContainText('Iglu does not take this token.')
})

test('whoever leaves at the provider is out of Iglu at once, and comes back with it', async ({ page, browser }) => {
  test.slow()
  await asCarol(page)
  await page.evaluate(() => fetch('/api/me/identities/oidc', { method: 'DELETE' })) // left by an earlier run
  expect(await change(page, { changes: [{ key: 'identity.scim_enabled', value: true }] })).toBe(200)
  const token = `iglu_scim_${randomBytes(32).toString('hex')}`
  const made = await page.evaluate(
    (sha256) =>
      fetch('/api/admin/scim/tokens', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ label: 'Leavers', sha256, days: 30, addresses: [] }) }).then((r) => r.status),
    createHash('sha256').update(token).digest('hex'),
  )
  expect(made).toBe(201)
  const send = async (what: string) => {
    await page.goto('/mock/scim')
    await page.getByLabel('SCIM token').fill(token)
    await page.getByRole('button', { name: what }).click()
    await expect(page.getByText(/^Sent\. It took/)).toBeVisible()
  }
  await send('Send everybody')
  const wes = await browserAt(browser, '10.90.34.10')
  await signInAs(wes, 'Firm ID', 'Wes Wong')
  await expect(wes.getByRole('button', { name: 'Sign out', exact: true })).toBeVisible()

  await send('Somebody leaves')
  await wes.goto('/profile')
  await expect(wes.getByRole('link', { name: 'Sign in with Firm ID' })).toBeVisible()
  await signInAs(wes, 'Firm ID', 'Wes Wong')
  await expect(wes.getByRole('alert')).toContainText('Your account doesn’t have access to Iglu.')
  await page.goto('/admin/users')
  await page.getByRole('searchbox', { name: 'Search' }).fill('wes@firm.example')
  await page.getByRole('combobox', { name: 'Status' }).selectOption('suspended')
  const left = page.getByRole('listitem').filter({ hasText: 'Suspended by the SCIM directory' })
  await expect(left).toContainText('Wes Wong')
  await expect(left).toContainText('They come back when it has them as active again.')
  await expect(left.getByRole('button', { name: /^Reinstate/ })).toHaveCount(0) // an admin cannot overrule the directory
  await sound(page)
  await shot(page, 'scim-leaver', left)

  // An admin whom the provider has not sent cannot keep out everybody else like her.
  await page.goto(settings)
  const panel = page.getByRole('region', { name: 'SCIM directory' })
  await expect(panel).toContainText('who could not sign in with “Let in only people of the SCIM directory” on')
  expect(await change(page, { changes: [{ key: 'identity.scim_required', value: true }] })).toBe(409)

  await send('Send everybody')
  await signInAs(wes, 'Firm ID', 'Wes Wong')
  await expect(wes.getByRole('button', { name: 'Sign out', exact: true })).toBeVisible()
})

test('the firm makes it the company sign-in once every condition is met', async ({ page, browser }) => {
  test.slow()
  const link = async (at: Page, person: string) => {
    await at.goto('/profile')
    const accounts = at.getByRole('region', { name: 'Linked accounts' })
    await accounts.getByRole('button', { name: /^Link Firm ID/ }).click()
    await pick(at, person)
    await expect(accounts.getByText('Firm ID linked.')).toBeVisible()
  }
  const lucy = await browserAt(browser, '10.90.34.8')
  await signInAs(lucy, 'Microsoft', 'Lucy Lopez')
  await expect(lucy.getByRole('button', { name: 'Sign out', exact: true })).toBeVisible()
  await asCarol(page)
  for (const at of [page, lucy]) await at.evaluate(() => fetch('/api/me/identities/oidc', { method: 'DELETE' })) // left by a run that stopped half way
  // Without SCIM nobody tells Iglu who the managers are, so a rule that names only them has nobody.
  expect(await change(page, { changes: [{ key: 'identity.scim_enabled', value: false }] })).toBe(200)
  await page.evaluate(() =>
    fetch('/api/admin/policies', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ name: 'Managers sign off', description: '', kind: 'grant', fields: { 'features.download_approval': { approvers: ['line_manager'] } } }),
    }),
  )
  await page.goto(settings)
  const panel = page.getByRole('region', { name: 'Company sign-in' })
  const conditions = panel.getByRole('list', { name: 'Conditions' })
  const move = panel.getByRole('button', { name: 'Make Firm ID the company sign-in' })
  await expect(conditions.getByText('Missing')).toHaveCount(6)
  await expect(move).toBeDisabled()

  // The role for the provider's group, while she is not in it: nobody gives themselves one. Then her own account and a test with it.
  const given = await page.evaluate(async () => {
    const { roles } = (await (await fetch('/api/admin/roles')).json()) as { roles: { id: string; name: string }[] }
    const body = { role_id: roles.find((r) => r.name === 'admin')?.id, principal_type: 'oidc_group', principal_id: 'iglu-admin', scope: { type: 'global' }, reason: 'Browser tests' }
    return (await fetch('/api/admin/role-assignments', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) })).status
  })
  expect([201, 409]).toContain(given) // 409: left by a run that stopped half way
  await link(page, 'Carol Clark')
  await expect(page.getByRole('region', { name: 'Linked accounts' })).toContainText('Subject ID mock-sub-carol') // for the emergency admin list
  await page.goto(settings)
  await page.getByRole('region', { name: 'OpenID Connect sign-in' }).getByRole('button', { name: 'Test sign-in' }).click()
  await pick(page, 'Carol Clark')
  await expect(conditions.getByText('Missing')).toHaveCount(1)
  await expect(conditions).toContainText('Only 1 person would hold the admin role')
  await link(lucy, 'Lucy Lopez')
  const erin = await browserAt(browser, '10.90.34.9')
  await signInAs(erin, 'Microsoft', 'Erin Evans') // an auditor through an Entra group
  await expect(erin.getByRole('button', { name: 'Sign out', exact: true })).toBeVisible()
  await page.reload()
  await expect(conditions.getByText('Missing')).toHaveCount(0)

  await panel.getByText('What the change would do').click()
  await expect(panel.getByRole('list', { name: 'People who lose roles' })).toContainText('Erin Evans')
  const managers = panel.getByRole('list', { name: 'Rules that need a line manager' })
  await expect(managers).toContainText('Download approval in the policy Managers sign off')
  await sound(page)
  await panel.scrollIntoViewIfNeeded()
  await shot(page, 'company-sign-in')
  await move.click()
  const dialog = page.getByRole('dialog', { name: 'Make Firm ID the company sign-in?' })
  await expect(dialog.getByRole('list', { name: 'Role assignments that stop counting' })).toBeVisible()
  await sound(page)
  await dialog.getByRole('button', { name: 'Change it and sign out' }).click()

  // Every admin signs in again, and the button that makes them one comes first.
  await expect(page.getByText('The company sign-in has changed. To work as an admin, sign in with Firm ID.')).toBeVisible()
  await expect(page.locator('.signin__providers a').first()).toHaveText('Sign in with Firm ID')
  await sound(page)
  await lucy.goto('/profile')
  await expect(lucy.getByRole('link', { name: 'Sign in with Firm ID' })).toBeVisible()
  await page.getByRole('link', { name: 'Sign in with Firm ID' }).click()
  await pick(page, 'Carol Clark')
  await expect(page.getByRole('button', { name: 'Sign out', exact: true })).toBeVisible()
  await page.goto(settings)
  await expect(panel.getByRole('button', { name: 'Make Microsoft the company sign-in' })).toBeEnabled()
  await expect(panel).toContainText('since Firm ID does not send its people by SCIM')
  await expect(managers).toBeVisible()
  await sound(page)
  await shot(page, 'company-sign-in-managers', managers)

  // The way back from the host, when nobody can.
  expect(igluAdmin(['company-provider', 'microsoft'])).toContain('microsoft is now the company sign-in. Admin sessions ended: 1.')
  await page.goto(settings)
  await expect(page.getByRole('link', { name: 'Sign in with Microsoft' })).toBeVisible()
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
