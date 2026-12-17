import AxeBuilder from '@axe-core/playwright'
import { expect, type Page } from '@playwright/test'

export const scan = (page: Page) => new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21aa', 'wcag22aa']).analyze()
export const overflow = (page: Page) => page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)

// Waits for fonts and the entrance animation, so scans and screenshots see the settled page.
export async function settled(page: Page) {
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

export async function signInAs(page: Page, provider: 'Microsoft' | 'GitHub', person: string) {
  await page.goto('/sign-in')
  await page.getByRole('link', { name: `Sign in with ${provider}` }).click()
  await expect(page.getByRole('heading', { name: 'Choose who to sign in as' })).toBeVisible()
  await page.getByRole('link', { name: person }).click()
}
