import { clientAddress, expect, overflow, scan, settled, signInAs, test } from './helpers'

const iPhone = 'Mozilla/5.0 (iPhone; CPU iPhone OS 19_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/19.0 Mobile/15E148 Safari/604.1'

// "Sign out other sessions" ends a person's sessions everywhere, so each
// project signs in as someone no other test uses.
const people: Record<string, string> = { desktop: 'Rita Rossi', 'phone-360': 'Quinn Quist' }

test('profile lists your sessions and signs out the others', async ({ page, browser }, testInfo) => {
  const person = people[testInfo.project.name]
  await signInAs(page, 'Microsoft', person)
  await page.getByRole('link', { name: person }).click()
  await expect(page).toHaveURL(/\/profile$/)
  await expect(page.getByRole('heading', { name: 'Profile', level: 1 })).toBeVisible()
  const sessions = page.getByRole('list', { name: 'Sessions' }).getByRole('listitem')
  const signOutOthers = page.getByRole('button', { name: 'Sign out other sessions' })

  // Sessions left by an earlier run would make the list unpredictable.
  await expect(sessions.first()).toContainText('This session')
  if ((await sessions.count()) > 1) {
    await signOutOthers.click()
    await expect(page.getByRole('status')).toContainText('signed out')
    await page.reload()
  }
  await expect(sessions).toHaveCount(1)

  // A second browser signs in as the same person.
  const phone = await browser.newContext({
    userAgent: iPhone,
    baseURL: testInfo.project.use.baseURL,
    extraHTTPHeaders: { 'X-Forwarded-For': clientAddress(`phone of ${testInfo.testId}`) },
  })
  const phonePage = await phone.newPage()
  await signInAs(phonePage, 'Microsoft', person)
  await expect(phonePage.getByRole('heading', { name: 'Dashboard' })).toBeVisible()

  await page.reload()
  await expect(sessions).toHaveCount(2)
  await expect(sessions.nth(0)).toContainText('This session')
  await expect(sessions.nth(0)).toContainText('Microsoft')
  await expect(sessions.nth(1)).toContainText('Safari on iPhone')
  await expect(sessions.nth(1)).not.toContainText('This session')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  if (process.env.IGLU_SCREENSHOTS === '1') {
    await page.screenshot({ path: `../docs/screenshots/profile-${testInfo.project.name}.png`, fullPage: true })
  }

  await signOutOthers.click()
  await expect(page.getByRole('status')).toHaveText('1 other session signed out.')
  await expect(page.getByRole('status')).toBeFocused()
  await expect(sessions).toHaveCount(1)
  await expect(signOutOthers).toHaveCount(0)
  await settled(page)
  expect((await scan(page)).violations).toEqual([])

  // The other browser is signed out; this one is not.
  await phonePage.reload()
  await expect(phonePage).toHaveURL(/\/sign-in$/)
  await phone.close()
  await page.reload()
  await expect(page.getByText('You’re not signed in anywhere else.')).toBeVisible()

  // When the list cannot be loaded the page says so and offers a retry.
  await page.route('**/api/me/sessions', (route) => route.abort())
  await page.reload()
  await expect(page.getByRole('alert')).toContainText('Can’t load your sessions')
  await expect(page.getByRole('heading', { name: 'Account', exact: true })).toBeVisible()
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  if (process.env.IGLU_SCREENSHOTS === '1') {
    await page.screenshot({ path: `../docs/screenshots/profile-error-${testInfo.project.name}.png`, fullPage: true })
  }
  await page.unroute('**/api/me/sessions')
  await page.getByRole('button', { name: 'Try again' }).click()
  await expect(sessions).toHaveCount(1)

  // The top bar leads back to the dashboard.
  await page.getByRole('link', { name: 'Iglu, go to the dashboard' }).click()
  await expect(page.getByRole('heading', { name: 'Dashboard' })).toBeVisible()
})
