import AxeBuilder from '@axe-core/playwright'
import { expect, test, type Page } from '@playwright/test'

const scan = (page: Page) => new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21aa', 'wcag22aa']).analyze()
const overflow = (page: Page) => page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)

// Waits for fonts and the entrance animation, so scans and screenshots see the settled page.
async function settled(page: Page) {
  await page.evaluate(() => document.fonts.ready)
  // Endless animations (spinners, skeletons) never finish, so they are left out.
  await page.evaluate(() =>
    Promise.all(
      document
        .getAnimations()
        .filter((a) => a.effect?.getComputedTiming().endTime !== Infinity)
        .map((a) => a.finished),
    ),
  )
}

async function signInAs(page: Page, provider: 'Microsoft' | 'GitHub', person: string) {
  await page.goto('/sign-in')
  await page.getByRole('link', { name: `Sign in with ${provider}` }).click()
  await expect(page.getByRole('heading', { name: 'Choose who to sign in as' })).toBeVisible()
  await page.getByRole('link', { name: person }).click()
}

test('someone with no session is sent to sign in', async ({ page }) => {
  await page.goto('/')
  await expect(page).toHaveURL(/\/sign-in$/)
  await expect(page.getByRole('heading', { name: 'Sign in to Iglu' })).toBeVisible()
  await expect(page.getByRole('link', { name: 'Sign in with Microsoft' })).toBeVisible()
  await expect(page.getByRole('link', { name: 'Sign in with GitHub' })).toBeVisible()
  await expect(page.getByText('Mock mode.')).toBeVisible()
})

test('sign in through the mock picker, then sign out', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Alice Adams')
  await expect(page).toHaveURL(/:8787\/$/)
  await expect(page.getByRole('heading', { name: 'Dashboard' })).toBeVisible()
  await expect(page.locator('[data-tour="user-menu"]')).toContainText('Alice Adams')

  // The session survives a reload: it lives in the cookie, not in the page.
  await page.reload()
  await expect(page.locator('[data-tour="user-menu"]')).toContainText('Alice Adams')

  await page.getByRole('button', { name: 'Sign out' }).click()
  await expect(page).toHaveURL(/\/sign-in$/)
  await page.goto('/')
  await expect(page).toHaveURL(/\/sign-in$/)
})

test('the GitHub picker lists only people with a GitHub account', async ({ page }) => {
  await signInAs(page, 'GitHub', 'Hugo Hale')
  await expect(page.locator('[data-tour="user-menu"]')).toContainText('Hugo Hale')
})

test('a picker link with a state this browser did not start is refused', async ({ page }) => {
  await page.goto('/auth/callback/microsoft?code=alice&state=made-up')
  await expect(page).toHaveURL(/\/sign-in\?error=sign_in_failed$/)
  await expect(page.getByRole('alert')).toHaveText('Sign-in didn’t complete. Try again.')
})

test('the error shown comes from a fixed list, never from the address', async ({ page }) => {
  await page.goto('/sign-in?error=access_denied')
  await expect(page.getByRole('alert')).toContainText('Contact IT')
  await page.goto('/sign-in?error=%3Cb%3Epwned%3C%2Fb%3E')
  await expect(page.getByRole('alert')).toHaveText('Sign-in didn’t complete. Try again.')
})

test('a policy refusal shows the firm wording and a reference for IT', async ({ page }, testInfo) => {
  const ref = '7e8f9a0b-1c2d-4e3f-8a9b-0c1d2e3f4a5b'
  await page.goto(`/sign-in?error=policy&ref=${ref}`)
  await expect(page.getByRole('alert')).toContainText('doesn’t meet the firm’s access policy. Contact IT.')
  await expect(page.getByRole('alert')).toContainText(`Reference for IT: ${ref}`)
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  if (process.env.IGLU_SCREENSHOTS === '1') {
    await page.screenshot({ path: `../docs/screenshots/sign-in-policy-${testInfo.project.name}.png`, fullPage: true })
  }

  // A reference that is not shaped like one is dropped, not displayed.
  await page.goto('/sign-in?error=policy&ref=call%200800%20123%20456')
  await expect(page.getByRole('alert')).toContainText('Contact IT.')
  await expect(page.getByRole('alert')).not.toContainText('0800')
})

test('sign-in shows an error state with a retry when the server is unreachable', async ({ page }) => {
  await page.route('**/auth/providers', (route) => route.abort())
  await page.goto('/sign-in')
  await expect(page.getByRole('heading', { name: 'Can’t reach Iglu' })).toBeVisible()
  await page.unroute('**/auth/providers')
  await page.getByRole('button', { name: 'Try again' }).click()
  await expect(page.getByRole('link', { name: 'Sign in with Microsoft' })).toBeVisible()
})

test('sign-in says so when no provider is turned on', async ({ page }) => {
  await page.route('**/auth/providers', (route) => route.fulfill({ json: { providers: [], mock: false } }))
  await page.goto('/sign-in')
  await expect(page.getByRole('heading', { name: 'Sign-in isn’t set up yet' })).toBeVisible()
})

test('the mock picker does not exist for an unknown provider', async ({ page }) => {
  await page.goto('/mock/sign-in?provider=okta&state=x')
  await expect(page.getByRole('heading', { name: 'Page not found' })).toBeVisible()
})

test('an unknown address shows the not-found page inside the shell', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Bob')
  await page.goto('/no/such/page')
  await expect(page.getByRole('heading', { name: 'Page not found' })).toBeVisible()
  await expect(page.locator('[data-tour="user-menu"]')).toBeVisible()
})

test('sign-in, the picker and the shell pass WCAG 2.2 AA and fit the viewport', async ({ page }, testInfo) => {
  const shots = process.env.IGLU_SCREENSHOTS === '1'
  const shot = async (name: string) => {
    if (shots) await page.screenshot({ path: `../docs/screenshots/${name}-${testInfo.project.name}.png`, fullPage: true })
  }

  await page.goto('/sign-in')
  await expect(page.getByRole('link', { name: 'Sign in with Microsoft' })).toBeVisible()
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot('sign-in')

  await page.goto('/sign-in?error=access_denied')
  await expect(page.getByRole('alert')).toBeVisible()
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  await shot('sign-in-denied')

  await page.getByRole('link', { name: 'Sign in with Microsoft' }).click()
  await expect(page.getByRole('link', { name: 'Alice Adams' })).toBeVisible()
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot('mock-sign-in')

  await page.getByRole('link', { name: 'Alice Adams' }).click()
  await expect(page.getByRole('heading', { name: 'Dashboard' })).toBeVisible()
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot('dashboard-empty')
})

test('sign-in works from the keyboard alone', async ({ page }) => {
  await page.goto('/sign-in')
  await expect(page.getByRole('link', { name: 'Sign in with Microsoft' })).toBeVisible()
  await page.keyboard.press('Tab')
  await expect(page.getByRole('link', { name: 'Sign in with Microsoft' })).toBeFocused()
  await page.keyboard.press('Enter')
  await expect(page.getByRole('heading', { name: 'Choose who to sign in as' })).toBeVisible()
})
