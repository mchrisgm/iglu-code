import { createHash } from 'node:crypto'
import AxeBuilder from '@axe-core/playwright'
import { expect, test as base, type Page } from '@playwright/test'

/** A stable made-up client address for a name, in 10.0.0.0/8. */
export function clientAddress(name: string): string {
  const [a, b, c] = createHash('sha256').update(name).digest()
  return `10.${a}.${b}.${c}`
}

/**
 * `test` with every browser arriving from its own client address, the way
 * separate people would through the firm's reverse proxy. The server limits
 * requests and sign-ins per client; without this the whole suite would share
 * one allowance.
 */
export const test = base.extend({
  extraHTTPHeaders: async ({}, use, testInfo) => {
    await use({ 'X-Forwarded-For': clientAddress(testInfo.testId) })
  },
})

export { expect }

export const scan = (page: Page) => new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21aa', 'wcag22aa']).analyze()
export const overflow = (page: Page) => page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)

// Waits for fonts and the entrance animation, so scans and screenshots see the settled page.
export async function settled(page: Page) {
  await page.evaluate(() => document.fonts.ready)
  // Endless animations (spinners, skeletons) never finish, so they are left out.
  // An animation that is cancelled (its element went away, or another took its
  // place) rejects `finished` with an AbortError; it is over all the same.
  await page.evaluate(() =>
    Promise.all(
      document
        .getAnimations()
        .filter((a) => a.effect?.getComputedTiming().endTime !== Infinity)
        .map((a) => a.finished.catch(() => undefined)),
    ),
  )
}

export async function signInAs(page: Page, provider: 'Microsoft' | 'GitHub', person: string) {
  await page.goto('/sign-in')
  await page.getByRole('link', { name: `Sign in with ${provider}` }).click()
  await expect(page.getByRole('heading', { name: 'Choose who to sign in as' })).toBeVisible()
  await page.getByRole('link', { name: person }).click()
}
