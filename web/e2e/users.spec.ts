import { clientAddress, expect, overflow, scan, settled, signInAs, test } from './helpers'

// Suspending someone ends their sessions in every test, so each project
// suspends someone no test near it uses: not Ivan, who holds the rates in
// usage.spec.ts. This spec runs last of its project, so on desktop its
// neighbours are the first phone specs too.
const people: Record<string, string> = { desktop: 'Nina Nash', 'phone-360': 'Pete Park' }

test('helpdesk finds a person, suspends them and reinstates them', async ({ page, browser }, testInfo) => {
  const person = people[testInfo.project.name]
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.getByRole('link', { name: 'Admin', exact: true }).click()
  await page.getByRole('navigation', { name: 'Admin' }).getByRole('link', { name: 'Users' }).click()
  await expect(page).toHaveURL(/\/admin\/users$/)
  await expect(page.getByRole('heading', { name: 'Users', level: 1 })).toBeVisible()
  const users = page.getByRole('list', { name: 'Users' })
  const row = users.getByRole('listitem').filter({ hasText: person })
  await page.getByRole('searchbox', { name: 'Search' }).fill(person.split(' ')[0].toUpperCase())
  // An earlier run that stopped half way may have left them suspended.
  await expect(users.or(page.getByText('No people match'))).toBeVisible()
  if (await row.getByRole('button', { name: `Reinstate ${person}` }).isVisible()) {
    await row.getByRole('button', { name: `Reinstate ${person}` }).click()
    await expect(row.getByRole('button', { name: `Suspend ${person}` })).toBeVisible()
  }

  // The person is signed in somewhere else.
  const theirs = await browser.newContext({
    baseURL: testInfo.project.use.baseURL,
    extraHTTPHeaders: { 'X-Forwarded-For': clientAddress(`other browser of ${testInfo.testId}`) },
  })
  const theirPage = await theirs.newPage()
  await signInAs(theirPage, 'Microsoft', person)
  await expect(theirPage.getByRole('heading', { name: 'Dashboard' })).toBeVisible()

  await page.reload()
  const mine = users.getByRole('listitem').filter({ hasText: 'Carol Clark' })
  await expect(mine).toContainText('carol@firm.example')
  await expect(mine).toContainText('Technology')
  await expect(mine).toContainText('CC-300')
  await expect(mine).toContainText('Last signed in')
  // Nobody suspends themselves.
  await expect(mine.getByRole('button')).toHaveCount(0)
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  if (process.env.IGLU_SCREENSHOTS === '1') {
    await page.screenshot({ path: `../docs/screenshots/users-${testInfo.project.name}.png`, fullPage: true })
  }

  await page.getByRole('searchbox', { name: 'Search' }).fill(person)
  await expect(users.getByRole('listitem')).toHaveCount(1)
  await row.getByRole('button', { name: `Suspend ${person}` }).click()
  const dialog = page.getByRole('dialog', { name: `Suspend ${person}?` })
  await expect(dialog).toContainText('cannot sign in until someone reinstates them')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  if (process.env.IGLU_SCREENSHOTS === '1') {
    await page.screenshot({ path: `../docs/screenshots/users-suspend-${testInfo.project.name}.png` })
  }
  // Backing out changes nothing.
  await dialog.getByRole('button', { name: 'Keep them active' }).click()
  await expect(dialog).toHaveCount(0)
  await expect(row).not.toContainText('Suspended')

  await row.getByRole('button', { name: `Suspend ${person}` }).click()
  await dialog.getByRole('button', { name: 'Suspend', exact: true }).click()
  await expect(page.getByRole('status').filter({ hasText: 'is suspended' })).toHaveText(`${person} is suspended and signed out everywhere.`)
  await expect(row).toContainText('Suspended by a person')
  await expect(row.getByRole('button', { name: `Suspend ${person}` })).toHaveCount(0)

  // Their other browser is signed out and cannot get back in.
  await theirPage.reload()
  await expect(theirPage).toHaveURL(/\/sign-in$/)
  await signInAs(theirPage, 'Microsoft', person)
  await expect(theirPage).toHaveURL(/\/sign-in\?error=access_denied$/)

  // The status filter finds them.
  await page.getByRole('searchbox', { name: 'Search' }).fill('')
  await page.getByRole('combobox', { name: 'Status' }).selectOption({ label: 'Suspended' })
  await expect(row).toBeVisible()
  await expect(users.getByRole('listitem').filter({ hasText: 'Carol Clark' })).toHaveCount(0)
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  if (process.env.IGLU_SCREENSHOTS === '1') {
    await page.screenshot({ path: `../docs/screenshots/users-suspended-${testInfo.project.name}.png`, fullPage: true })
  }

  await row.getByRole('button', { name: `Reinstate ${person}` }).click()
  await expect(page.getByRole('status').filter({ hasText: 'can sign in' })).toHaveText(`${person} can sign in again.`)
  await signInAs(theirPage, 'Microsoft', person)
  await expect(theirPage.getByRole('heading', { name: 'Dashboard' })).toBeVisible()

  // Signing out everywhere takes nothing else away.
  await page.getByRole('combobox', { name: 'Status' }).selectOption({ label: 'Everyone' })
  await page.getByRole('searchbox', { name: 'Search' }).fill(person)
  await row.getByRole('button', { name: `Sign ${person} out everywhere` }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Sign out everywhere' }).click()
  await expect(page.getByRole('status').filter({ hasText: 'signed out' })).toHaveText(`${person} is signed out everywhere.`)
  await theirPage.reload()
  await expect(theirPage).toHaveURL(/\/sign-in$/)
  await theirs.close()
})

test('suspending one of the last admins is refused with the reason', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Lucy Lopez') // so Iglu knows her
  await page.getByRole('button', { name: 'Sign out', exact: true }).click()
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.goto('/admin/users')
  await page.getByRole('searchbox', { name: 'Search' }).fill('lucy')
  await page.getByRole('button', { name: 'Suspend Lucy Lopez' }).click()
  const dialog = page.getByRole('dialog', { name: 'Suspend Lucy Lopez?' })
  await dialog.getByRole('button', { name: 'Suspend', exact: true }).click()
  await expect(dialog.getByRole('alert')).toContainText('Iglu needs at least 2 people with the admin role')
  await dialog.getByRole('button', { name: 'Keep them active' }).click()
  await expect(page.getByRole('list', { name: 'Users' }).getByRole('listitem').filter({ hasText: 'Lucy Lopez' })).not.toContainText('Suspended')
})

test('someone who reads users but cannot suspend them sees the list without the actions', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Erin Evans') // auditor
  await page.goto('/admin/users')
  const users = page.getByRole('list', { name: 'Users' })
  await expect(users.getByRole('listitem').filter({ hasText: 'Erin Evans' })).toBeVisible()
  await expect(users.getByRole('button')).toHaveCount(0)
})

test('the list says when nobody matches, when it is not yours to read, and when it could not load', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.goto('/admin/users')
  await page.getByRole('searchbox', { name: 'Search' }).fill('zzzz')
  await expect(page.getByText('No people match “zzzz”')).toBeVisible()
  await page.getByRole('button', { name: 'Clear search' }).click()
  await expect(page.getByRole('list', { name: 'Users' })).toBeVisible()
  await expect(page.getByRole('searchbox', { name: 'Search' })).toHaveValue('')

  let fail = true
  await page.route('**/api/admin/users*', (route) => (fail ? route.fulfill({ status: 500, json: { error: 'internal', message: 'x' } }) : route.continue()))
  await page.reload()
  await expect(page.getByText('Unable to load people')).toBeVisible()
  fail = false
  await page.getByRole('button', { name: 'Try again' }).click()
  await expect(page.getByRole('list', { name: 'Users' })).toBeVisible()

  await page.getByRole('button', { name: 'Sign out', exact: true }).click()
  await signInAs(page, 'Microsoft', 'Dave Diaz') // no role
  await page.goto('/admin/users')
  await expect(page.getByText('You don’t have access to the list of people')).toBeVisible()
})
