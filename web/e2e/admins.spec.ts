import { clientAddress, expect, overflow, scan, settled, signInAs, test } from './helpers'

// Signing someone out everywhere ends their sessions in every test, so each
// project signs out someone whom no test uses at the same time.
const people: Record<string, string> = { desktop: 'Quinn Quist', 'phone-360': 'Rita Rossi' }

test('an admin sees who holds a role and signs one of them out everywhere', async ({ page, browser }, testInfo) => {
  const person = people[testInfo.project.name]
  // The person is signed in somewhere else.
  const theirs = await browser.newContext({
    baseURL: testInfo.project.use.baseURL,
    extraHTTPHeaders: { 'X-Forwarded-For': clientAddress(`other browser of ${testInfo.testId}`) },
  })
  const theirPage = await theirs.newPage()
  await signInAs(theirPage, 'Microsoft', person)
  await expect(theirPage.getByRole('heading', { name: 'Dashboard' })).toBeVisible()

  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.getByRole('link', { name: 'Admin', exact: true }).click()
  await page.getByRole('link', { name: 'Admins', exact: true }).click()
  await expect(page).toHaveURL(/\/admin\/admins$/)
  const admins = page.getByRole('list', { name: 'Admins' })
  const row = admins.getByRole('listitem').filter({ hasText: person })
  const mine = admins.getByRole('listitem').filter({ hasText: 'Carol Clark' })

  // How each role is held, and whether the person has an admin session open.
  await expect(mine).toContainText('admin')
  await expect(mine).toContainText('Through Entra group')
  await expect(mine).toContainText('Whole organisation')
  await expect(mine).toContainText('Signs in with Microsoft')
  await expect(row).toContainText(/\d+ admin sessions?, last active/)
  // When they last acted as an admin (issue 59).
  await expect(row).toContainText(/Last admin action|No admin action on record/)
  // You sign yourself out from Profile, not here.
  await expect(mine.getByRole('button')).toHaveCount(0)
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  if (process.env.IGLU_SCREENSHOTS === '1') {
    await page.screenshot({ path: `../docs/screenshots/admins-${testInfo.project.name}.png`, fullPage: true })
  }

  await row.getByRole('button', { name: `Sign ${person} out everywhere` }).click()
  const dialog = page.getByRole('dialog', { name: `Sign ${person} out everywhere?` })
  await expect(dialog).toContainText('They keep their roles and can sign in again')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  if (process.env.IGLU_SCREENSHOTS === '1') {
    await page.screenshot({ path: `../docs/screenshots/admins-sign-out-${testInfo.project.name}.png` })
  }
  // Backing out changes nothing.
  await dialog.getByRole('button', { name: 'Keep them signed in' }).click()
  await expect(dialog).toHaveCount(0)
  await expect(row).toContainText(/\d+ admin sessions?, last active/)

  await row.getByRole('button', { name: `Sign ${person} out everywhere` }).click()
  await dialog.getByRole('button', { name: 'Sign out everywhere' }).click()
  // The list loads again behind the notice, and its placeholder is a status too.
  await expect(page.getByRole('status').filter({ hasText: 'signed out' })).toHaveText(`${person} is signed out everywhere.`)
  await expect(row).toContainText('No admin session')

  // Their other browser is signed out; the admin is not.
  await theirPage.reload()
  await expect(theirPage).toHaveURL(/\/sign-in$/)
  await page.reload()
  await expect(admins).toBeVisible()
  await theirs.close()
})

test('someone who reads roles but cannot suspend people sees the directory without the action', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Erin Evans') // auditor: reads roles
  await page.goto('/admin/admins')
  const admins = page.getByRole('list', { name: 'Admins' })
  await expect(admins.getByRole('listitem').filter({ hasText: 'Erin Evans' })).toContainText('auditor')
  await expect(admins.getByRole('button')).toHaveCount(0)
})

test('the directory says when it is not yours to read, and when it could not load', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Dave Diaz') // no role
  await page.goto('/admin/admins')
  await expect(page.getByText('You don’t have access to the admin directory')).toBeVisible()

  await page.getByRole('button', { name: 'Sign out', exact: true }).click()
  await signInAs(page, 'Microsoft', 'Carol Clark')
  let fail = true
  await page.route('**/api/admin/admins', (route) => (fail ? route.fulfill({ status: 500, json: { error: 'internal', message: 'x' } }) : route.continue()))
  await page.goto('/admin/admins')
  await expect(page.getByText('Unable to load the admin directory')).toBeVisible()
  fail = false
  await page.getByRole('button', { name: 'Try again' }).click()
  await expect(page.getByRole('list', { name: 'Admins' })).toBeVisible()
})
